package updater

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Large archives are fetched as several byte ranges at once. On long,
// lossy paths (for example mainland China to Cloudflare) one TCP stream can
// fall to tens of KB/s while the link has far more room; parallel ranges
// recover most of it (FEN-1250). Each range resumes from its own part file,
// so a retry or fallback URL continues where every range stopped.
var (
	parallelMinBytes int64 = 16 << 20
	parallelParts          = 4
)

// fetchAsset downloads asset to dest, using parallel ranges when the server
// supports them and the archive is large, otherwise a single resumable stream.
func fetchAsset(ctx context.Context, client *http.Client, asset Asset, expectedSum, dest string, opts progressOptions) error {
	if handled, err := fetchAssetParallel(ctx, client, asset, expectedSum, dest, opts); handled {
		return err
	}
	if opts.metrics != nil && opts.metrics.parallelFailed && opts.metrics.fallback == "" {
		opts.metrics.fallBack("parallel_error")
	}
	removeParts(dest)
	return fetchAssetOnce(ctx, client, asset, expectedSum, dest, opts)
}

func partPath(dest string, i int) string { return fmt.Sprintf("%s.part%d", dest, i) }

func removeParts(dest string) {
	for i := 0; i < parallelParts; i++ {
		_ = os.Remove(partPath(dest, i))
	}
}

// fetchAssetParallel reports handled=false when the single-stream path should
// run instead: a partial or finished single-stream file already exists, the
// archive is small, or the server does not serve byte ranges.
func fetchAssetParallel(ctx context.Context, client *http.Client, asset Asset, expectedSum, dest string, opts progressOptions) (bool, error) {
	if parallelParts < 2 {
		return false, nil
	}
	if _, err := os.Stat(dest); err == nil {
		return false, nil
	}
	if asset.Size > 0 && asset.Size < parallelMinBytes {
		return false, nil
	}
	if opts.onStep != nil {
		opts.onStep(StepDownload)
	}
	total, full, err := probeRange(ctx, client, asset, expectedSum, dest, opts)
	if err != nil || full {
		return true, err
	}
	if opts.metrics != nil && total > 0 {
		opts.metrics.size = total
	}
	if total < parallelMinBytes || (asset.Size > 0 && total != asset.Size) {
		if total > 0 && total < parallelMinBytes {
			opts.metrics.fallBack("below_threshold")
		}
		if asset.Size > 0 && total > 0 && total != asset.Size {
			opts.metrics.fallBack("size_mismatch")
		}
		return false, nil
	}

	if opts.metrics != nil {
		opts.metrics.method, opts.metrics.parts, opts.metrics.fallback = "parallel", 0, ""
	}
	type span struct{ start, end int64 } // inclusive
	spans := make([]span, parallelParts)
	var done int64
	for i := range spans {
		spans[i].start = total * int64(i) / int64(parallelParts)
		spans[i].end = total*int64(i+1)/int64(parallelParts) - 1
		if info, err := os.Stat(partPath(dest, i)); err == nil {
			if info.Size() > spans[i].end-spans[i].start+1 {
				_ = os.Remove(partPath(dest, i))
			} else {
				done += info.Size()
			}
		}
	}

	var mu sync.Mutex
	report := func(n int64) {
		mu.Lock()
		defer mu.Unlock()
		done += n
		if opts.onProgress != nil {
			opts.onProgress(done, total)
		}
	}
	report(0)

	partCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	// The first failure is the cause; siblings then stop as canceled.
	var firstErr error
	var errOnce sync.Once
	var wg sync.WaitGroup
	for i, sp := range spans {
		if opts.metrics != nil {
			info, err := os.Stat(partPath(dest, i))
			if err != nil || info.Size() < sp.end-sp.start+1 {
				opts.metrics.parts++
			}
		}
		wg.Add(1)
		go func(i int, sp span) {
			defer wg.Done()
			if err := fetchRange(partCtx, client, asset, partPath(dest, i), sp.start, sp.end, total, report); err != nil {
				errOnce.Do(func() { firstErr = err })
				cancel()
			}
		}(i, sp)
	}
	wg.Wait()
	if ctx.Err() != nil {
		return true, ctx.Err()
	}
	if firstErr != nil {
		return true, firstErr
	}

	if opts.onStep != nil {
		opts.onStep(StepVerify)
	}
	if err := joinParts(dest, parallelParts); err != nil {
		_ = os.Remove(dest)
		return true, err
	}
	removeParts(dest)
	if !strings.EqualFold(fileSHA256(dest), expectedSum) {
		_ = os.Remove(dest)
		return true, fmt.Errorf("%s failed SHA-256 verification", asset.Name)
	}
	return true, nil
}

// probeRange asks for one byte and returns the full size when the server
// answers 206 with a matching Content-Range. A server that ignores ranges
// answers 200 with the whole archive; that response is saved and verified
// as the download itself (full=true) instead of being requested again.
func probeRange(ctx context.Context, client *http.Client, asset Asset, expectedSum, dest string, opts progressOptions) (total int64, full bool, err error) {
	attemptCtx, cancelAttempt := context.WithCancel(ctx)
	defer cancelAttempt()
	idle := time.AfterFunc(stallTimeout, cancelAttempt)
	defer idle.Stop()
	req, err := http.NewRequestWithContext(attemptCtx, http.MethodGet, asset.URL, nil)
	if err != nil {
		return 0, false, err
	}
	req.Header.Set("User-Agent", "Fennec-Updater")
	req.Header.Set("Range", "bytes=0-0")
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return 0, false, ctx.Err()
		}
		return 0, false, &NetError{Err: err}
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusPartialContent:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
		rest, ok := strings.CutPrefix(resp.Header.Get("Content-Range"), "bytes 0-0/")
		if !ok {
			opts.metrics.fallBack("invalid_content_range")
			return 0, false, nil
		}
		n, err := strconv.ParseInt(strings.TrimSpace(rest), 10, 64)
		if err != nil || n <= 0 {
			opts.metrics.fallBack("invalid_content_range")
			return 0, false, nil
		}
		return n, false, nil
	case resp.StatusCode == http.StatusOK:
		opts.metrics.fallBack("range_ignored")
		return 0, true, saveFullBody(ctx, attemptCtx, idle, resp, asset, expectedSum, dest, opts)
	case resp.StatusCode == http.StatusRequestedRangeNotSatisfiable:
		opts.metrics.fallBack("range_unsatisfiable")
		return 0, false, nil // empty object: the single stream handles it
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return 0, false, &NetError{Err: fmt.Errorf("download %s (%s): HTTP %d", asset.Name, req.URL.Host, resp.StatusCode)}
	default:
		return 0, false, fmt.Errorf("download %s (%s): HTTP %d", asset.Name, req.URL.Host, resp.StatusCode)
	}
}

// saveFullBody writes a complete 200 response to dest and verifies it, with
// the same stall, progress and error handling as fetchAssetOnce.
func saveFullBody(ctx, attemptCtx context.Context, idle *time.Timer, resp *http.Response, asset Asset, expectedSum, dest string, opts progressOptions) error {
	file, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	if opts.metrics != nil && resp.ContentLength > 0 {
		opts.metrics.size = resp.ContentLength
	}
	idle.Reset(stallTimeout)
	tracked := &stallReader{r: resp.Body, idle: idle}
	var reader io.Reader = tracked
	if opts.onProgress != nil {
		total := resp.ContentLength
		if total <= 0 {
			total = asset.Size
		}
		if total < 0 {
			total = 0
		}
		opts.onProgress(0, total)
		reader = &progressReader{r: tracked, total: total, report: opts.onProgress}
	}
	copied, copyErr := io.Copy(file, reader)
	if opts.metrics != nil && copyErr == nil {
		opts.metrics.size = copied
	}
	closeErr := file.Close()
	if copyErr != nil {
		if ctx.Err() == nil && (tracked.err != nil || attemptCtx.Err() != nil) {
			return &NetError{Err: copyErr}
		}
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	idle.Stop()
	if opts.onStep != nil {
		opts.onStep(StepVerify)
	}
	if !strings.EqualFold(fileSHA256(dest), expectedSum) {
		_ = os.Remove(dest)
		return fmt.Errorf("%s failed SHA-256 verification", asset.Name)
	}
	return nil
}

// fetchRange appends bytes [start+have, end] to path, where have is what the
// part file already holds. A stalled range aborts like a stalled stream.
func fetchRange(ctx context.Context, client *http.Client, asset Asset, path string, start, end, total int64, report func(int64)) error {
	var have int64
	if info, err := os.Stat(path); err == nil {
		have = info.Size()
	}
	if start+have > end {
		return nil
	}
	attemptCtx, cancelAttempt := context.WithCancel(ctx)
	defer cancelAttempt()
	idle := time.AfterFunc(stallTimeout, cancelAttempt)
	defer idle.Stop()

	req, err := http.NewRequestWithContext(attemptCtx, http.MethodGet, asset.URL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Fennec-Updater")
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start+have, end))
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &NetError{Err: err}
	}
	defer resp.Body.Close()
	want := fmt.Sprintf("bytes %d-%d/%d", start+have, end, total)
	switch {
	case resp.StatusCode == http.StatusPartialContent && resp.Header.Get("Content-Range") == want:
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return &NetError{Err: fmt.Errorf("download %s (%s): HTTP %d", asset.Name, req.URL.Host, resp.StatusCode)}
	case resp.StatusCode == http.StatusPartialContent || resp.StatusCode == http.StatusOK:
		// The server changed its answer mid-download (another object or no
		// ranges). Retry: the next attempt probes again and starts clean.
		_ = os.Remove(path)
		return &NetError{Err: fmt.Errorf("download %s (%s): unexpected range response %q", asset.Name, req.URL.Host, resp.Header.Get("Content-Range"))}
	default:
		return fmt.Errorf("download %s (%s): HTTP %d", asset.Name, req.URL.Host, resp.StatusCode)
	}

	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return err
	}
	idle.Reset(stallTimeout)
	tracked := &stallReader{r: io.LimitReader(resp.Body, end-start-have+1), idle: idle}
	_, copyErr := io.Copy(file, &countingReader{r: tracked, report: report})
	closeErr := file.Close()
	if copyErr != nil {
		if ctx.Err() == nil && (tracked.err != nil || attemptCtx.Err() != nil) {
			return &NetError{Err: copyErr}
		}
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if info, err := os.Stat(path); err != nil || info.Size() != end-start+1 {
		return &NetError{Err: fmt.Errorf("download %s (%s): range ended early", asset.Name, req.URL.Host)}
	}
	return nil
}

type countingReader struct {
	r      io.Reader
	report func(int64)
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if n > 0 {
		c.report(int64(n))
	}
	return n, err
}

func joinParts(dest string, parts int) error {
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	for i := 0; i < parts; i++ {
		in, err := os.Open(partPath(dest, i))
		if err != nil {
			out.Close()
			return err
		}
		_, err = io.Copy(out, in)
		in.Close()
		if err != nil {
			out.Close()
			return err
		}
	}
	return out.Close()
}
