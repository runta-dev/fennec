package preview

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"fennec/internal/sessionid"
)

const CacheLimit int64 = 512 << 20

var errContentInterrupted = errors.New("preview content interrupted")

type CachedPreview struct {
	Metadata Metadata `json:"metadata"`
	Path     string   `json:"path,omitempty"`
	Received int64    `json:"received"`
	Ready    bool     `json:"ready"`
	Failed   bool     `json:"failed"`
	Failure  string   `json:"failure,omitempty"`
}

type cacheJob struct {
	state      CachedPreview
	foreground bool
	promote    chan struct{}
	failedAt   time.Time
}

type Cache struct {
	Root       string
	Client     func(context.Context) (*http.Client, func(), error)
	mu         sync.Mutex
	jobs       map[string]*cacheJob
	background chan struct{}
}

func (c *Cache) Request(ctx context.Context, session, ref string, foreground bool) (CachedPreview, error) {
	if !sessionid.Valid(session) || !RefPattern.MatchString(ref) {
		return CachedPreview{}, ErrInvalid
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.jobs == nil {
		c.jobs = make(map[string]*cacheJob)
		c.background = make(chan struct{}, 1)
	}
	for key, job := range c.jobs {
		if job.state.Failed && time.Since(job.failedAt) > time.Minute {
			delete(c.jobs, key)
		}
	}
	key := session + "-" + ref
	if job := c.jobs[key]; job != nil {
		if foreground && !job.foreground {
			job.foreground = true
			close(job.promote)
		}
		if !job.state.Failed {
			return job.state, nil
		}
		delete(c.jobs, key)
		return job.state, nil
	}
	if err := os.MkdirAll(c.Root, 0700); err != nil {
		return CachedPreview{}, err
	}
	metadataPath := filepath.Join(c.Root, key+".json")
	var metadata Metadata
	if data, err := os.ReadFile(metadataPath); err == nil && json.Unmarshal(data, &metadata) == nil && validCacheMetadata(metadata, ref) {
		path := c.contentPath(metadata)
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Size() == metadata.Size {
			_ = os.Chtimes(filepath.Dir(path), time.Now(), time.Now())
			return CachedPreview{Metadata: metadata, Path: path, Received: metadata.Size, Ready: true}, nil
		}
	}
	if !foreground && len(c.jobs) >= 16 {
		return CachedPreview{}, nil
	}
	job := &cacheJob{foreground: foreground, promote: make(chan struct{})}
	c.jobs[key] = job
	go c.fetch(ctx, key, session, ref, job)
	return job.state, nil
}

const emptySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

func validCacheMetadata(metadata Metadata, ref string) bool {
	digest, err := hex.DecodeString(metadata.SHA256)
	if err != nil || len(digest) != sha256.Size || metadata.SHA256 != hex.EncodeToString(digest) || metadata.Ref != ref || !validName(metadata.Name) || metadata.Size < 0 || metadata.Size > MaxBytes {
		return false
	}
	if metadata.Size == 0 && metadata.SHA256 != emptySHA256 {
		return false
	}
	return true
}

func linkContent(payload, path string, size int64) error {
	if info, err := os.Stat(path); err == nil {
		if info.Mode().IsRegular() && info.Size() == size {
			if pInfo, pErr := os.Stat(payload); pErr == nil && os.SameFile(info, pInfo) {
				return nil
			}
		}
		_ = os.Remove(path)
	}
	if err := os.Link(payload, path); err != nil && !os.IsExist(err) {
		return err
	}
	return nil
}

func (c *Cache) contentPath(metadata Metadata) string {
	return filepath.Join(c.Root, metadata.SHA256, metadata.Name)
}

func (c *Cache) fetch(ctx context.Context, key, session, ref string, job *cacheJob) {
	err := c.download(ctx, session, ref, job)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		job.state.Failed = true
		job.state.Failure = cacheFailure(err)
		job.failedAt = time.Now()
		return
	}
	data, err := json.Marshal(job.state.Metadata)
	if err == nil {
		err = os.WriteFile(filepath.Join(c.Root, key+".json"), data, 0600)
	}
	if err != nil {
		job.state.Failed = true
		job.state.Failure = "cache_write"
		job.failedAt = time.Now()
		return
	}
	c.prune(job.state.Metadata.SHA256)
	delete(c.jobs, key)
}

func (c *Cache) download(ctx context.Context, session, ref string, job *cacheJob) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	c.mu.Lock()
	foreground := job.foreground
	c.mu.Unlock()
	if !foreground {
		select {
		case c.background <- struct{}{}:
			defer func() { <-c.background }()
		case <-job.promote:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	client, closeClient, err := c.Client(ctx)
	if err != nil {
		return err
	}
	defer closeClient()
	boundedClient := *client
	boundedClient.Timeout = 0
	client = &boundedClient
	endpoint := "http://preview.fennec/v1/sessions/" + session + "/previews/" + ref
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	var metadata Metadata
	err = json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&metadata)
	response.Body.Close()
	if response.StatusCode != http.StatusOK || err != nil || !validCacheMetadata(metadata, ref) {
		return ErrInvalid
	}
	c.mu.Lock()
	job.state.Metadata = metadata
	c.mu.Unlock()
	path := c.contentPath(metadata)
	payload := filepath.Join(filepath.Dir(path), ".content")
	if info, err := os.Stat(payload); err == nil && info.Mode().IsRegular() && info.Size() == metadata.Size {
		if err := linkContent(payload, path, metadata.Size); err != nil {
			return err
		}
	}
	if info, err := os.Stat(path); err == nil && info.Size() == metadata.Size {
		c.mu.Lock()
		job.state.Path = path
		job.state.Received = metadata.Size
		c.mu.Unlock()
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".pending-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	digest := sha256.New()
	var received int64
	for attempt := 0; attempt < 4; attempt++ {
		if attempt > 0 {
			timer := time.NewTimer(time.Duration(attempt) * 100 * time.Millisecond)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			}
		}
		request, _ = http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"/content", nil)
		request.Header.Set("If-Match", `"`+metadata.SHA256+`"`)
		if received > 0 {
			request.Header.Set("Range", fmt.Sprintf("bytes=%d-", received))
		}
		response, err = client.Do(request)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			continue
		}
		valid := response.StatusCode == http.StatusOK
		if received > 0 {
			valid = response.StatusCode == http.StatusPartialContent && response.Header.Get("Content-Range") == fmt.Sprintf("bytes %d-%d/%d", received, metadata.Size-1, metadata.Size)
		}
		if !valid || response.ContentLength != metadata.Size-received || response.Header.Get("ETag") != `"`+metadata.SHA256+`"` {
			response.Body.Close()
			return ErrInvalid
		}
		err = c.receiveContent(ctx, response.Body, io.MultiWriter(file, digest), metadata.Size, &received, job)
		response.Body.Close()
		if err == nil {
			break
		}
		if !errors.Is(err, errContentInterrupted) || ctx.Err() != nil {
			return err
		}
	}
	if err != nil {
		return err
	}
	if received != metadata.Size || hex.EncodeToString(digest.Sum(nil)) != metadata.SHA256 {
		return errors.New("preview content verification failed")
	}
	if err = file.Close(); err != nil {
		return err
	}
	if err = os.Rename(file.Name(), payload); err != nil {
		return err
	}
	if err = linkContent(payload, path, metadata.Size); err != nil {
		return err
	}
	c.mu.Lock()
	job.state.Path = path
	c.mu.Unlock()
	return nil
}

func (c *Cache) receiveContent(ctx context.Context, body io.Reader, destination io.Writer, size int64, received *int64, job *cacheJob) error {
	buffer := make([]byte, 64<<10)
	reader := io.LimitReader(body, size-*received+1)
	for {
		count, readErr := reader.Read(buffer)
		if count > 0 {
			if *received+int64(count) > size {
				return ErrInvalid
			}
			if _, err := destination.Write(buffer[:count]); err != nil {
				return err
			}
			*received += int64(count)
			c.mu.Lock()
			job.state.Received = *received
			foreground := job.foreground
			c.mu.Unlock()
			if !foreground {
				timer := time.NewTimer(time.Duration(count) * time.Second / (256 << 10))
				select {
				case <-timer.C:
				case <-job.promote:
					timer.Stop()
				case <-ctx.Done():
					timer.Stop()
					return ctx.Err()
				}
			}
		}
		if errors.Is(readErr, io.EOF) {
			if *received != size {
				return fmt.Errorf("%w: %w", errContentInterrupted, io.ErrUnexpectedEOF)
			}
			return nil
		}
		if readErr != nil {
			if retryContent(readErr) {
				return fmt.Errorf("%w: %w", errContentInterrupted, readErr)
			}
			return readErr
		}
	}
}

func retryContent(err error) bool {
	var networkError net.Error
	return errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) || errors.As(err, &networkError)
}

func cacheFailure(err error) string {
	var networkError net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &networkError) && networkError.Timeout():
		return "timeout"
	case retryContent(err):
		return "interrupted"
	case errors.Is(err, ErrInvalid):
		return "invalid_response"
	default:
		return "verification_or_storage"
	}
}

func (c *Cache) prune(keep string) {
	c.pruneToLimit(keep, CacheLimit)
}

func (c *Cache) pruneToLimit(keep string, limit int64) {
	entries, _ := os.ReadDir(c.Root)
	type cachedDirectory struct {
		name string
		size int64
		used time.Time
	}
	var directories []cachedDirectory
	var total int64
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		item := cachedDirectory{name: entry.Name(), used: info.ModTime()}
		files, _ := os.ReadDir(filepath.Join(c.Root, entry.Name()))
		for _, file := range files {
			if info, err := file.Info(); err == nil {
				item.size += info.Size()
			}
		}
		total += item.size
		directories = append(directories, item)
	}
	sort.Slice(directories, func(first, second int) bool { return directories[first].used.Before(directories[second].used) })
	for _, item := range directories {
		if total <= limit {
			break
		}
		active := item.name == keep
		for _, job := range c.jobs {
			active = active || job.state.Metadata.SHA256 == item.name
		}
		if !active && os.RemoveAll(filepath.Join(c.Root, item.name)) == nil {
			total -= item.size
			for _, entry := range entries {
				if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
					continue
				}
				path := filepath.Join(c.Root, entry.Name())
				data, err := os.ReadFile(path)
				var metadata Metadata
				if err == nil && json.Unmarshal(data, &metadata) == nil && metadata.SHA256 == item.name {
					_ = os.Remove(path)
				}
			}
		}
	}
}
