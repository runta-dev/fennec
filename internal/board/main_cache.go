package board

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// cachedMain holds an immutable snapshot of a project's main channel keyed by
// its underlying file identities so repeated reads avoid re-parsing channel.json.
type cachedMain struct {
	channelKey            fileKey
	followupsKey          fileKey
	computersKey          fileKey
	requestsDirKey        fileKey
	staleChecked          bool
	pendingReqKeys        map[int]fileKey
	channel               MainChannel
	mainMessages          []MainMessage
	head                  MainHead
	stamp                 string
	hasPendingInteractive bool
	hasUndeliveredForm    bool
	hasInlineThumbnail    bool
}

var mainChannels sync.Map // mainDir -> *cachedMain

func statKeyOrZero(path string) (fileKey, error) {
	key, err := statKey(path)
	if errors.Is(err, os.ErrNotExist) {
		return fileKey{}, nil
	}
	return key, err
}

// MainFileKey identifies one on-disk version of a main-channel file without
// reading its contents.
type MainFileKey = fileKey

// StatMainFile returns path's current MainFileKey, or the zero key if absent.
func StatMainFile(path string) MainFileKey {
	key, _ := statKeyOrZero(path)
	return key
}

func invalidateMainCache(mainDir string) {
	mainChannels.Delete(mainDir)
}

func mainHasPendingInteractive(messages []MainMessage) bool {
	for _, message := range messages {
		if message.Form != nil && message.Form.State == "pending" && message.Form.Number != 0 {
			return true
		}
		if message.Proposal != nil && message.Proposal.Decision != nil && message.Proposal.State == ProposalPending && message.Proposal.Decision.Number != 0 {
			return true
		}
		if message.Computer != nil && message.Computer.State == "active" && message.Computer.Number != 0 {
			return true
		}
	}
	return false
}

func mainHasUndeliveredForm(messages []MainMessage) bool {
	for _, message := range messages {
		if message.Form != nil && message.Form.State == "submitted" && !message.Form.Delivered && message.Form.Number != 0 {
			return true
		}
	}
	return false
}

func mainHasInlineThumbnail(messages []MainMessage) bool {
	for _, message := range messages {
		for _, attachment := range message.Attachments {
			if attachment.Thumbnail != "" {
				return true
			}
		}
	}
	return false
}

func pendingInteractiveRequestKeys(s Store, project string, messages []MainMessage) map[int]fileKey {
	keys := map[int]fileKey{}
	record := func(number int) {
		if number == 0 {
			return
		}
		if _, exists := keys[number]; exists {
			return
		}
		key, _ := statKeyOrZero(s.requestPath(project, number))
		keys[number] = key
	}
	for _, message := range messages {
		if message.Form != nil && message.Form.State == "pending" && message.Form.Number != 0 {
			record(message.Form.Number)
		}
		if message.Proposal != nil && message.Proposal.Decision != nil && message.Proposal.State == ProposalPending && message.Proposal.Decision.Number != 0 {
			record(message.Proposal.Decision.Number)
		}
		if message.Computer != nil && message.Computer.State == "active" && message.Computer.Number != 0 {
			record(message.Computer.Number)
		}
	}
	return keys
}

func cloneMainChannel(c MainChannel) MainChannel {
	return cloneMainChannelWithMessages(c, c.Messages)
}

func cloneMainChannelWithMessages(c MainChannel, messages []MainMessage) MainChannel {
	if messages != nil {
		c.Messages = slices.Clone(messages)
	} else {
		c.Messages = nil
	}
	if c.ClientMessages != nil {
		c.ClientMessages = maps.Clone(c.ClientMessages)
	}
	if c.NeedsFollowups != nil {
		c.NeedsFollowups = maps.Clone(c.NeedsFollowups)
	}
	if c.Ends != nil {
		c.Ends = maps.Clone(c.Ends)
	}
	if c.SignInNoticed != nil {
		v := *c.SignInNoticed
		c.SignInNoticed = &v
	}
	if c.InFlight != nil {
		v := *c.InFlight
		c.InFlight = &v
	}
	if c.Removed != nil {
		c.Removed = slices.Clone(c.Removed)
	}
	return c
}

func (e *cachedMain) mainChannel() MainChannel {
	return cloneMainChannelWithMessages(e.channel, e.mainMessages)
}

func buildCachedMain(c MainChannel, channelKey, followupsKey, computersKey fileKey) *cachedMain {
	filtered := withoutAgendaEvents(c.Messages)
	headChannel := c
	headChannel.Messages = filtered
	return &cachedMain{
		channelKey:            channelKey,
		followupsKey:          followupsKey,
		computersKey:          computersKey,
		channel:               c,
		mainMessages:          filtered,
		head:                  headChannel.Head(),
		stamp:                 c.Stamp(),
		hasPendingInteractive: mainHasPendingInteractive(c.Messages),
		hasUndeliveredForm:    mainHasUndeliveredForm(c.Messages),
		hasInlineThumbnail:    mainHasInlineThumbnail(c.Messages),
	}
}

func (s Store) cachedMainEntry(project string) (*cachedMain, error) {
	if err := checkMainProject(project); err != nil {
		return nil, err
	}
	mainDir := s.MainDir(project)
	channelKey, err := statKeyOrZero(s.mainPath(project))
	if err != nil {
		return nil, err
	}
	followupsKey, err := statKeyOrZero(filepath.Join(mainDir, "needs-followups.json"))
	if err != nil {
		return nil, err
	}
	computersKey, err := statKeyOrZero(filepath.Join(mainDir, "computers.json"))
	if err != nil {
		return nil, err
	}
	if cached, ok := mainChannels.Load(mainDir); ok {
		entry := cached.(*cachedMain)
		if entry.channelKey == channelKey && entry.followupsKey == followupsKey && entry.computersKey == computersKey {
			return entry, nil
		}
	}
	c, err := s.readMainUncached(project)
	if err != nil {
		return nil, err
	}
	entry := buildCachedMain(c, channelKey, followupsKey, computersKey)
	mainChannels.Store(mainDir, entry)
	return entry, nil
}

func (s Store) closeStaleFormsCached(project string, entry *cachedMain) (bool, error) {
	if !entry.hasPendingInteractive {
		return false, nil
	}
	requestsDir := filepath.Join(s.projectDir(project), "requests")
	requestsDirKey, err := statKeyOrZero(requestsDir)
	if err != nil {
		return false, err
	}
	if entry.staleChecked && entry.requestsDirKey == requestsDirKey {
		if requestsDirKey.mtime == 0 || time.Since(time.Unix(0, requestsDirKey.mtime)) > time.Second {
			return false, nil
		}
		same := true
		for number, want := range entry.pendingReqKeys {
			got, _ := statKeyOrZero(s.requestPath(project, number))
			if got != want {
				same = false
				break
			}
		}
		if same {
			return false, nil
		}
	}
	changed, err := s.closeStaleForms(project, entry.channel)
	if err != nil || changed {
		return changed, err
	}
	updated := *entry
	updated.staleChecked = true
	updated.requestsDirKey = requestsDirKey
	updated.pendingReqKeys = pendingInteractiveRequestKeys(s, project, entry.channel.Messages)
	mainChannels.CompareAndSwap(s.MainDir(project), entry, &updated)
	return false, nil
}

func (s Store) resolveMainEntry(project string) (*cachedMain, error) {
	entry, err := s.cachedMainEntry(project)
	if err != nil {
		return nil, err
	}
	if entry.hasPendingInteractive {
		changed, err := s.closeStaleFormsCached(project, entry)
		if err != nil {
			return nil, err
		}
		if changed {
			entry, err = s.cachedMainEntry(project)
			if err != nil {
				return nil, err
			}
		}
	}
	if entry.hasInlineThumbnail {
		if _, err := s.changeMain(project, func(*MainChannel) error { return nil }); err != nil {
			return nil, err
		}
		entry, err = s.cachedMainEntry(project)
		if err != nil {
			return nil, err
		}
	}
	return entry, nil
}

func (s Store) mainHead(project string) (MainHead, bool, error) {
	entry, err := s.resolveMainEntry(project)
	if err != nil {
		return MainHead{}, false, err
	}
	return entry.head, entry.hasPendingInteractive, nil
}
