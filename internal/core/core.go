// Package core is the single orchestration entry point: incoming share →
// recognize → fetch → analyze → store cards → notify channel. It consumes
// the pinned port.Store / port.Channel interfaces, capture.Fetcher and the
// analyze/research clients; no HTTP, no Telegram, no persistence decisions.
package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"sparkkeep/internal/analyze"
	"sparkkeep/internal/asr"
	"sparkkeep/internal/capture"
	"sparkkeep/internal/config"
	"sparkkeep/internal/feed"
	"sparkkeep/internal/joplin"
	"sparkkeep/internal/notion"
	"sparkkeep/internal/obsidian"
	"sparkkeep/internal/port"
	"sparkkeep/internal/research"
	"sparkkeep/internal/sanitizehtml"
	"sparkkeep/internal/urlnorm"
	"sparkkeep/internal/webhook"
)

// Describer reads an image and returns a text digest. Satisfied by
// *analyze.Client.
type Describer interface {
	Describe(ctx context.Context, img capture.File, hint string) (string, error)
}

// Transcriber turns audio into text. Satisfied by *asr.Client.
type Transcriber interface {
	Transcribe(ctx context.Context, f capture.File) (string, error)
}

var (
	tagStripRe    = regexp.MustCompile(`<[^>]*>`)
	scriptStyleRe = regexp.MustCompile(`(?is)<script[^>]*>.*?</script>|<style[^>]*>.*?</style>`)
)

type urlLock struct {
	mu       sync.Mutex
	refCount int
}

// Service wires the pipeline together. Channel is left nil until the
// channel adapter attaches it (web/main wiring); a nil Channel is a no-op
// in Notify.
type Service struct {
	Store             port.Store
	Channel           port.Channel
	Hub               port.ChannelHub
	Fetcher           capture.Fetcher // recognize+fetch (field named Fetcher: Capture collided with the method)
	Analyze           *analyze.Client
	Vision            Describer           // nil disables image digests
	ASR               Transcriber         // nil disables transcription
	Runner            *research.Runner    // field named Runner: Research collided with the method
	Router            *analyze.Router     // per-role LLM routing
	UploadDir         string              // "" disables upload retention
	UploadMaxAgeDays  int                 // 0 disables age-based cleanup
	UploadMaxSizeMB   int                 // 0 disables size-based cleanup
	FFmpegBin         string              // "" disables video audio extraction
	Webhook           *webhook.Dispatcher // outbound webhook dispatcher
	Logf              func(format string, args ...any)
	WG                sync.WaitGroup
	QueueConcurrency  int
	QueuePollInterval time.Duration
	Clock             func() time.Time
	Config            config.Config
	tgToken           string
	tgCancel          context.CancelFunc
	channelMu         sync.Mutex
	queueWakeup       chan struct{}
	queueWorkerStop   context.CancelFunc
	workerMu          sync.Mutex
	researchMu        sync.Mutex
	ctx               context.Context
	mu                sync.RWMutex

	captureMu    sync.Mutex
	captureLocks map[string]*urlLock

	// Auto-export settings (populated from store on demand)
	autoExportMu       sync.RWMutex
	autoExportObsidian bool
	autoExportNotion   bool
	autoExportJoplin   bool
}

func (s *Service) now() time.Time {
	if s.Clock != nil {
		return s.Clock()
	}
	return time.Now().UTC()
}

func (s *Service) ClientFor(role string) *analyze.Client {
	return s.clientFor(role)
}

func (s *Service) clientFor(role string) *analyze.Client {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.Router != nil {
		if c := s.Router.For(role); c != nil {
			return c
		}
	}
	return s.Analyze
}

func (s *Service) describerForVision() Describer {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.Router != nil {
		if c := s.Router.For(analyze.RoleVision); c != nil {
			return c
		}
	}
	if s.Vision != nil {
		return s.Vision
	}
	return s.Analyze
}

// GoResearch runs Research in a background goroutine tracked by s.WG.
// It executes detached from any transient caller request cancellations (e.g., HTTP
// request timeouts or Telegram callback handlers), while still canceling cleanly
// if the service itself is shutting down (via s.ctx).
func (s *Service) GoResearch(ctx context.Context, cardID int64, playbookID ...*int64) {
	var bgCtx context.Context
	if s.ctx != nil {
		if ctx != nil {
			detached := context.WithoutCancel(ctx)
			var cancel context.CancelFunc
			bgCtx, cancel = context.WithCancel(detached)
			context.AfterFunc(s.ctx, cancel)
		} else {
			bgCtx = s.ctx
		}
	} else {
		if ctx != nil {
			bgCtx = context.WithoutCancel(ctx)
		} else {
			bgCtx = context.Background()
		}
	}
	s.WG.Add(1)
	go func() {
		defer s.WG.Done()
		defer func() {
			if r := recover(); r != nil {
				buf := make([]byte, 4096)
				n := runtime.Stack(buf, false)
				s.Logf("core: panic in GoResearch (card %d): %v\n%s", cardID, r, buf[:n])
			}
		}()
		if err := s.Research(bgCtx, cardID, playbookID...); err != nil && !errors.Is(err, port.ErrResearchActive) {
			s.Logf("core: background research %d: %v", cardID, err)
		}
	}()
}

// New constructs a Service with the default capture adapter, an analyze
// client and research runner for cfg, and logf (default log.Printf).
func New(ctx context.Context, st port.Store, cfg config.Config, logf func(format string, args ...any)) *Service {
	base := cfg.LLMBase
	key := cfg.LLMKey
	model := cfg.LLMModel
	if st != nil {
		if k, err := st.GetSetting(ctx, "llm_key"); err == nil && k != "" {
			key = k
		}
		if b, err := st.GetSetting(ctx, "llm_base"); err == nil && b != "" {
			base = b
		}
		if m, err := st.GetSetting(ctx, "llm_model"); err == nil && m != "" {
			model = m
		}
	}

	var profiles []analyze.Profile
	var roles map[string]string
	var tokenCaps map[string]int
	if st != nil {
		if val, err := st.GetSetting(ctx, "llm_profiles"); err == nil && strings.TrimSpace(val) != "" {
			_ = json.Unmarshal([]byte(val), &profiles)
		}
		if val, err := st.GetSetting(ctx, "llm_roles"); err == nil && strings.TrimSpace(val) != "" {
			_ = json.Unmarshal([]byte(val), &roles)
		}
		if val, err := st.GetSetting(ctx, "llm_token_caps"); err == nil && strings.TrimSpace(val) != "" {
			_ = json.Unmarshal([]byte(val), &tokenCaps)
		}
	}

	if len(profiles) == 0 {
		profiles = []analyze.Profile{{
			ID:        "default",
			Name:      "Default",
			BaseURL:   base,
			APIKey:    key,
			Model:     model,
			IsDefault: true,
		}}
	}

	router := analyze.NewRouter(analyze.RouterConfig{
		Profiles:  profiles,
		Roles:     roles,
		TokenCaps: tokenCaps,
	})

	triageClient := router.For(analyze.RoleTriage)
	visionClient := router.For(analyze.RoleVision)
	planClient := router.For(analyze.RoleResearchPlan)
	synthClient := router.For(analyze.RoleResearchSynthesis)

	s := &Service{
		Store: st,
		Fetcher: capture.Capture{
			HeadlessEnabled: cfg.HeadlessEnabled,
			ChromeBin:       cfg.ChromeBin,
			YtDlpBin:        cfg.YtDlpBin,
			CookiesFile:     cfg.CookiesFile,
			TranscriptLangs: cfg.TranscriptLangs,
		},
		Analyze:           triageClient,
		Vision:            visionClient,
		ASR:               asr.New(cfg),
		Runner:            research.NewWithClients(cfg, planClient, synthClient),
		Router:            router,
		UploadDir:         cfg.UploadDir,
		UploadMaxAgeDays:  cfg.UploadMaxAgeDays,
		UploadMaxSizeMB:   cfg.UploadMaxSizeMB,
		FFmpegBin:         ffmpegBin(cfg),
		Webhook:           webhook.NewDispatcher(st, logf),
		Logf:              logf,
		QueueConcurrency:  1,
		QueuePollInterval: 1 * time.Second,
		Clock:             func() time.Time { return time.Now().UTC() },
		Config:            cfg,
		queueWakeup:       make(chan struct{}, 1),
		ctx:               ctx,
	}
	if s.Webhook != nil {
		s.Webhook.JoinWaitGroup(&s.WG)
	}
	if s.Logf == nil {
		s.Logf = log.Printf
	}
	return s
}

// UpdateLLMConfig updates active LLM client parameters dynamically.
func (s *Service) UpdateLLMConfig(base, key, model string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.Analyze != nil {
		if base != "" {
			s.Analyze.BaseURL = base
		}
		s.Analyze.APIKey = key
		if model != "" {
			s.Analyze.Model = model
			s.Analyze.VisionModel = model
		}
	}
	if s.Router != nil {
		s.Router.UpdateDefaultProfile(base, key, model)
		s.Analyze = s.Router.For(analyze.RoleTriage)
		s.Vision = s.Router.For(analyze.RoleVision)
		if s.Runner != nil {
			s.Runner.PlanLLM = s.Router.For(analyze.RoleResearchPlan)
			s.Runner.SynthesisLLM = s.Router.For(analyze.RoleResearchSynthesis)
		}
	}
}

// RebuildRouter re-reads profile, role and cap settings from store and refreshes the router and clients.
func (s *Service) RebuildRouter(ctx context.Context) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	var profiles []analyze.Profile
	var roles map[string]string
	var tokenCaps map[string]int

	if s.Store != nil {
		if val, err := s.Store.GetSetting(ctx, "llm_profiles"); err == nil && strings.TrimSpace(val) != "" {
			_ = json.Unmarshal([]byte(val), &profiles)
		}
		if val, err := s.Store.GetSetting(ctx, "llm_roles"); err == nil && strings.TrimSpace(val) != "" {
			_ = json.Unmarshal([]byte(val), &roles)
		}
		if val, err := s.Store.GetSetting(ctx, "llm_token_caps"); err == nil && strings.TrimSpace(val) != "" {
			_ = json.Unmarshal([]byte(val), &tokenCaps)
		}
	}

	if len(profiles) == 0 {
		base := ""
		model := ""
		key := ""
		if s.Store != nil {
			base, _ = s.Store.GetSetting(ctx, "llm_base")
			model, _ = s.Store.GetSetting(ctx, "llm_model")
			key, _ = s.Store.GetSetting(ctx, "llm_key")
		}
		if base == "" && model == "" && s.Analyze != nil {
			base = s.Analyze.BaseURL
			model = s.Analyze.Model
			key = s.Analyze.APIKey
		}
		if base != "" || model != "" {
			profiles = []analyze.Profile{{
				ID:        "default",
				Name:      "Default",
				BaseURL:   base,
				APIKey:    key,
				Model:     model,
				IsDefault: true,
			}}
		}
	}

	var httpCl *http.Client
	if s.Router != nil {
		httpCl = s.Router.HTTPClient()
	} else if s.Analyze != nil {
		httpCl = s.Analyze.HTTP
	}

	// Role mappings always apply: role routing is a core capability.
	newRouter := analyze.NewRouter(analyze.RouterConfig{
		Profiles:   profiles,
		Roles:      roles,
		TokenCaps:  tokenCaps,
		HTTPClient: httpCl,
	})

	s.Router = newRouter
	s.Analyze = newRouter.For(analyze.RoleTriage)
	s.Vision = newRouter.For(analyze.RoleVision)
	if s.Runner != nil {
		s.Runner.PlanLLM = newRouter.For(analyze.RoleResearchPlan)
		s.Runner.SynthesisLLM = newRouter.For(analyze.RoleResearchSynthesis)
	}
	return nil
}

// SetRouter replaces the active LLMRouter on the service and refreshes dependent clients.
func (s *Service) SetRouter(router *analyze.Router) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.Router = router
	if router != nil {
		s.Analyze = router.For(analyze.RoleTriage)
		s.Vision = router.For(analyze.RoleVision)
		if s.Runner != nil {
			s.Runner.PlanLLM = router.For(analyze.RoleResearchPlan)
			s.Runner.SynthesisLLM = router.For(analyze.RoleResearchSynthesis)
		}
	}
}

// ffmpegBin returns a usable ffmpeg path or "" when it is not installed.
// Video input without ffmpeg degrades to a Note rather than a failure.
func ffmpegBin(cfg config.Config) string {
	if v := os.Getenv("SPARKKEEP_FFMPEG_BIN"); v != "" {
		return v
	}
	for _, candidate := range []string{cfg.FFmpegBin, "ffmpeg"} {
		if candidate == "" {
			continue
		}
		if p, err := exec.LookPath(candidate); err == nil {
			return p
		}
	}
	return ""
}

// Capture recognizes raw and runs the full pipeline. It is a convenience
// wrapper kept for the text/link path so existing callers and tests are
// unaffected by the switch to CaptureShare.
func (s *Service) Capture(ctx context.Context, raw string) ([]int64, error) {
	return s.CaptureShare(ctx, s.Fetcher.Recognize(raw))
}

// CaptureShare runs the full pipeline for an incoming share and returns the ids
// of the created cards. It never breaks on an LLM failure: the failure
// degrades into a stored "Analysis failed" card so the source + retry
// button survive. All cards are stored even if a later notify fails.
func (s *Service) CaptureShare(ctx context.Context, share capture.Share) ([]int64, error) {
	var existingCap *port.Capture
	sourceURL := strings.TrimSpace(share.URL)
	// Key the per-URL lock on the normalized URL so concurrent captures that
	// differ only by tracking params, host case, fragment, or trailing slash
	// are serialized against each other.
	lockKey := sourceURL
	if n := urlnorm.Normalize(sourceURL); n != "" {
		lockKey = n
	}
	if sourceURL != "" {
		s.captureMu.Lock()
		if s.captureLocks == nil {
			s.captureLocks = make(map[string]*urlLock)
		}
		lk, ok := s.captureLocks[lockKey]
		if !ok {
			lk = &urlLock{}
			s.captureLocks[lockKey] = lk
		}
		lk.refCount++
		s.captureMu.Unlock()

		lk.mu.Lock()
		defer func() {
			lk.mu.Unlock()
			s.captureMu.Lock()
			lk.refCount--
			if lk.refCount == 0 {
				delete(s.captureLocks, lockKey)
			}
			s.captureMu.Unlock()
		}()

		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}

	dupMode := strings.ToLower(strings.TrimSpace(share.DuplicateMode))
	if sourceURL != "" && s.Store != nil && dupMode != "new" {
		capRec, capErr := s.Store.GetCaptureByNormalizedURL(ctx, sourceURL)
		// GetCaptureByNormalizedURL already falls back to pre-v23 rows by source_url.
		if capErr != nil && !errors.Is(capErr, port.ErrNotFound) {
			return nil, capErr
		}
		if capErr == nil {
			card, cardErr := s.linkedCardForCapture(ctx, capRec)
			if cardErr == nil {
				if derr := s.handleDuplicate(ctx, capRec, &card, share.Caption); derr != nil {
					s.Logf("core: duplicate handle: %v", derr)
				}
				return []int64{}, nil
			}
			if !errors.Is(cardErr, port.ErrNotFound) {
				return nil, cardErr
			}
			// If no card exists (e.g. previous attempt was discarded by noise gate), allow re-triage!
			existingCap = &capRec
		} else {
			existingCard, err := s.findLegacyCardByURL(ctx, sourceURL)
			if err == nil {
				cap := port.Capture{
					SourceURL: existingCard.SourceURL,
					Title:     existingCard.Title,
				}
				if derr := s.handleDuplicate(ctx, cap, &existingCard, share.Caption); derr != nil {
					s.Logf("core: duplicate handle legacy: %v", derr)
				}
				return []int64{}, nil
			}
			if !errors.Is(err, port.ErrNotFound) {
				return nil, err
			}
		}
	}

	fetched := s.resolve(ctx, share)

	var capRow port.Capture
	if existingCap != nil {
		capRow = *existingCap
		capRow.Title = clipRunes(fetched.Title, 1000)
		capRow.Description = clipRunes(fetched.Description, 5000)
		capRow.Text = clipRunes(fetched.Text, 50000)
		capRow.Caption = clipRunes(fetched.Caption, 5000)
		capRow.Transcript = clipRunes(fetched.Transcript, 50000)
		capRow.ImageDigest = clipRunes(fetched.ImageDigest, 5000)
		if fetched.CoverImage != "" {
			capRow.CoverImage = fetched.CoverImage
		}
		if fetched.ArticleHTML != "" {
			capRow.ArticleHTML = fetched.ArticleHTML
			capRow.ArticleTruncated = fetched.ArticleTruncated
		}
		capRow.Notes = fetched.Notes
		if _, uerr := s.Store.UpdateCapture(ctx, capRow); uerr != nil {
			s.Logf("core: update existing capture %d: %v", capRow.ID, uerr)
		}
	} else {
		var cerr error
		capRow, cerr = s.persistCapture(ctx, share, fetched)
		if cerr != nil {
			if errors.Is(cerr, port.ErrConflict) || strings.Contains(cerr.Error(), "UNIQUE constraint failed") {
				if exCap, gerr := s.Store.GetCaptureBySourceURL(ctx, sourceURL); gerr == nil {
					if card, cardErr := s.linkedCardForCapture(ctx, exCap); cardErr == nil {
						if derr := s.handleDuplicate(ctx, exCap, &card, share.Caption); derr != nil {
							s.Logf("core: duplicate handle on conflict: %v", derr)
						}
						return []int64{}, nil
					}
					capRow = exCap
				}
			}
			s.Logf("core: persist capture %s: %v", share.URL, cerr)
		}
	}

	llmClient := s.clientFor(analyze.RoleTriage)
	if llmClient == nil {
		return nil, errors.New("core: no LLM client configured for triage")
	}
	var prof *port.UserProfile
	if s.Store != nil {
		if val, err := s.Store.GetSetting(ctx, "user_profile"); err == nil && strings.TrimSpace(val) != "" {
			var p port.UserProfile
			if json.Unmarshal([]byte(val), &p) == nil && !p.IsEmpty() {
				prof = &p
			}
		}
		if prof == nil || prof.Language == "" {
			if loc, err := s.Store.GetSetting(ctx, "interface_locale"); err == nil && strings.TrimSpace(loc) != "" {
				if prof == nil {
					prof = &port.UserProfile{}
				}
				prof.Language = port.LocaleToLanguageName(strings.TrimSpace(loc))
			}
		}
	}
	if s.Store != nil {
		if types, err := s.Store.GetCardTypes(ctx); err == nil && len(types) > 0 {
			ctx = analyze.WithCardTypes(ctx, types)
		}
	}
	res, err := llmClient.Analyze(ctx, fetched, prof)
	if err != nil {
		s.Logf("core: analyze failed for %s: %v", share.URL, err)
		return s.failCard(ctx, fetched, share.URL, capRow.ID)
	}
	if res.Discarded || (len(res.Cards) == 0 && res.DiscardReason != "") {
		reason := res.DiscardReason
		if reason == "" {
			reason = "engagement bait or promotional hype with zero technical substance"
		}
		return nil, &port.NoiseGateError{
			Reason:    reason,
			CaptureID: capRow.ID,
		}
	}
	if len(res.Cards) == 0 {
		return []int64{}, nil
	}

	var ids []int64
	for _, idea := range res.Cards {
		url := firstURL(fetched, idea.Links, idea.References)
		card := cardFromIdea(idea, res, url, fetched.Caption)
		if capRow.ID > 0 {
			card.CaptureID = &capRow.ID
		}
		card.CoverImage = fetched.CoverImage
		card.SourceChannel = share.SourceChannel
		card.SourceChannelChatID = share.SourceChannelChatID
		card.SourceChannelMsgID = share.SourceChannelMsgID
		created, err := s.Store.CreateCard(ctx, card)
		if err != nil {
			return ids, err
		}
		ids = append(ids, created.ID)
		if s.Webhook != nil {
			s.Webhook.Dispatch(ctx, webhook.EventCardCreated, created)
		}
		if err := s.notify(ctx, port.Notification{Kind: "created", Card: created}); err != nil {
			s.Logf("core: notify created card %d: %v", created.ID, err)
		}
	}
	return ids, nil
}

func (s *Service) persistCapture(ctx context.Context, share capture.Share, fetched capture.Fetched) (port.Capture, error) {
	if s.Store == nil {
		return port.Capture{}, nil
	}
	kind := share.Kind
	if kind == "" {
		kind = fetched.Kind
	}
	if kind == "" {
		kind = capture.KindText
	}
	sourceURL := strings.TrimSpace(share.URL)
	capRecord := port.Capture{
		Kind:             kind,
		SourceURL:        sourceURL,
		NormalizedURL:    urlnorm.Normalize(sourceURL),
		SourceChannel:    share.SourceChannel,
		Title:            clipRunes(fetched.Title, 1000),
		Description:      clipRunes(fetched.Description, 5000),
		Text:             clipRunes(fetched.Text, 50000),
		Caption:          clipRunes(fetched.Caption, 5000),
		Transcript:       clipRunes(fetched.Transcript, 50000),
		ImageDigest:      clipRunes(fetched.ImageDigest, 5000),
		CoverImage:       fetched.CoverImage,
		ArticleHTML:      fetched.ArticleHTML,
		ArticleTruncated: fetched.ArticleTruncated,
		Notes:            fetched.Notes,
	}
	return s.Store.CreateCapture(ctx, capRecord)
}

// linkedCardForCapture returns the card that belongs to capRec: first the card
// linked by capture_id, then (only when none is linked) the oldest card with the
// same exact source_url. Only ErrNotFound triggers the fallback; real store
// errors are returned as-is.
func (s *Service) linkedCardForCapture(ctx context.Context, capRec port.Capture) (port.Card, error) {
	card, err := s.Store.GetCardByCaptureID(ctx, capRec.ID)
	if err == nil {
		return card, nil
	}
	if !errors.Is(err, port.ErrNotFound) {
		return port.Card{}, err
	}
	if strings.TrimSpace(capRec.SourceURL) == "" {
		return port.Card{}, port.ErrNotFound
	}
	return s.Store.GetCardBySourceURL(ctx, capRec.SourceURL)
}

// findLegacyCardByURL looks for a card that predates captures (card row without
// a capture row) by exact source_url, then by the normalized form of rawURL.
func (s *Service) findLegacyCardByURL(ctx context.Context, rawURL string) (port.Card, error) {
	card, err := s.Store.GetCardBySourceURL(ctx, rawURL)
	if err == nil || !errors.Is(err, port.ErrNotFound) {
		return card, err
	}
	norm := urlnorm.Normalize(rawURL)
	if norm != "" && norm != strings.TrimSpace(rawURL) {
		return s.Store.GetCardBySourceURL(ctx, norm)
	}
	return port.Card{}, port.ErrNotFound
}

// handleDuplicate records a repeat capture against the card the duplicate was
// matched to. When targetCard is nil the card is resolved from existingCap with
// the same rules as the duplicate lookup.
func (s *Service) handleDuplicate(ctx context.Context, existingCap port.Capture, targetCard *port.Card, caption string) error {
	caption = strings.TrimSpace(caption)
	var existing port.Card
	var err error
	if targetCard != nil {
		existing = *targetCard
	} else {
		existing, err = s.linkedCardForCapture(ctx, existingCap)
		if err != nil && existingCap.ID == 0 && errors.Is(err, port.ErrNotFound) {
			existing, err = s.findLegacyCardByURL(ctx, existingCap.SourceURL)
		}
	}
	if err != nil {
		title := existingCap.Title
		if title == "" {
			title = existingCap.SourceURL
		}
		text := "Already captured: " + title
		return s.notify(ctx, port.Notification{
			Kind: "duplicate",
			Card: port.Card{Title: title, SourceURL: existingCap.SourceURL},
			Text: text,
		})
	}
	text := "Already captured: " + existing.Title
	if caption != "" {
		note := caption
		if existing.SourceNote != "" {
			note = existing.SourceNote + "\n\n" + caption
		}
		status := existing.Status
		if status == port.StatusShelved || status == port.StatusDismissed {
			status = port.StatusInbox
		}
		updated, uerr := s.Store.UpdateCard(ctx, existing.ID, port.CardPatch{Note: &note, Status: &status})
		if uerr != nil {
			s.Logf("core: append note to duplicate %d: %v", existing.ID, uerr)
		} else {
			existing = updated
			text = "Already captured, note added: " + existing.Title
		}
	}
	if nerr := s.notify(ctx, port.Notification{Kind: "duplicate", Card: existing, Text: text}); nerr != nil {
		s.Logf("core: notify duplicate: %v", nerr)
	}
	return nil
}

func (s *Service) handleDuplicateCard(ctx context.Context, card port.Card) error {
	cap := port.Capture{SourceURL: card.SourceURL, Title: card.Title}
	return s.handleDuplicate(ctx, cap, &card, card.SourceNote)
}

func cardFromIdea(idea analyze.Idea, res analyze.AnalysisResult, url, note string) port.Card {
	tldr := idea.TLDR
	whyCare := idea.WhyCare

	execSummary := idea.ExecutiveSummary
	valProp := idea.ValueProposition

	if tldr != "" || whyCare != "" {
		// New triage brief schema: strictly per-card, no post-level fallback
		if execSummary == "" {
			execSummary = tldr
		}
		if valProp == "" {
			valProp = whyCare
		}
	} else {
		// Legacy payload without tldr/why_care:
		if execSummary == "" {
			execSummary = res.ExecutiveSummary
		}
		if valProp == "" {
			valProp = res.ValueProposition
		}
		if tldr == "" {
			if execSummary != "" {
				tldr = execSummary
			} else {
				tldr = idea.Summary
			}
		}
		if whyCare == "" {
			whyCare = valProp
		}
	}

	actions := idea.ProposedActions
	if len(actions) == 0 {
		actions = res.ProposedActions
	}
	if actions == nil {
		actions = []string{}
	}
	refs := idea.References
	if refs == nil {
		refs = []port.Reference{}
	}
	claims := idea.Claims
	if claims == nil {
		claims = []string{}
	}
	openQuestions := idea.OpenQuestions
	if openQuestions == nil {
		openQuestions = []string{}
	}
	signals := port.Signals{
		Extraction:    "full",
		SourceQuality: "unknown",
	}
	if idea.Signals != nil {
		signals = *idea.Signals
	}
	if signals.Extraction == "" {
		signals.Extraction = "full"
	}
	if signals.SourceQuality == "" {
		signals.SourceQuality = "unknown"
	}
	worthiness := port.Worthiness{
		Level: "medium",
	}
	if idea.Worthiness != nil {
		worthiness = *idea.Worthiness
	}
	if worthiness.Level == "" {
		worthiness.Level = "medium"
	}
	cardType := idea.Type
	if cardType == "" {
		cardType = port.CardTypeIdea
	}
	summary := idea.Summary
	if summary == "" {
		summary = tldr
	}

	return port.Card{
		Title:            idea.Title,
		Summary:          summary,
		Horizon:          idea.Horizon,
		Tags:             idea.Tags,
		References:       refs,
		Type:             cardType,
		TLDR:             tldr,
		WhyCare:          whyCare,
		Claims:           claims,
		OpenQuestions:    openQuestions,
		Signals:          signals,
		Worthiness:       worthiness,
		SourceURL:        url,
		SourceNote:       note,
		Status:           port.StatusInbox,
		ExecutiveSummary: execSummary,
		ValueProposition: valProp,
		ProposedActions:  actions,
	}
}

// Research stores a 'queued' research row, runs the bounded research
// pipeline, persists the outcome and notifies. Any run failure marks the
// row 'failed' and notifies research_failed; it never panics.
func (s *Service) Research(ctx context.Context, cardID int64, playbookID ...*int64) error {
	card, err := s.Store.GetCard(ctx, cardID)
	if err != nil {
		return err
	}
	s.researchMu.Lock()
	if active, err := s.Store.HasActiveResearch(ctx, cardID); err != nil {
		s.researchMu.Unlock()
		return err
	} else if active {
		s.researchMu.Unlock()
		return port.ErrResearchActive
	}
	row, err := s.Store.CreateResearch(ctx, cardID, "", playbookID...)
	s.researchMu.Unlock()
	if err != nil {
		return err
	}
	rsRunning := port.ResearchStateRunning
	if _, cerr := s.Store.UpdateCard(ctx, cardID, port.CardPatch{ResearchState: &rsRunning}); cerr != nil {
		s.Logf("core: failed to set card %d research_state to running: %v", cardID, cerr)
	}
	return s.executeResearch(ctx, row, card)
}

func (s *Service) executeResearch(ctx context.Context, row port.Research, card port.Card) (err error) {
	defer func() {
		if r := recover(); r != nil {
			buf := make([]byte, 4096)
			n := runtime.Stack(buf, false)
			panicErr := fmt.Sprintf("panic: %v", r)
			s.Logf("core: research execution panic (row %d, card %d): %v\n%s", row.ID, card.ID, r, buf[:n])
			if s.Store != nil {
				_, _ = s.Store.SetResearch(ctx, row.ID, "failed", "", panicErr)
				rsFailed := port.ResearchStateFailed
				_, _ = s.Store.UpdateCard(ctx, card.ID, port.CardPatch{ResearchState: &rsFailed})
			}
			_ = s.notify(ctx, port.Notification{
				Kind: "research_failed",
				Res:  &port.Research{ID: row.ID, CardID: card.ID, Status: "failed", Error: panicErr},
				Text: panicErr,
			})
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	if s.Runner == nil {
		return errors.New("core: research runner not initialized")
	}
	runner := *s.Runner
	runner.Store = s.Store
	if s.Router != nil {
		runner.PlanLLM = s.Router.For(analyze.RoleResearchPlan)
		runner.SynthesisLLM = s.Router.For(analyze.RoleResearchSynthesis)
	}
	findings, err := runner.RunWithID(ctx, card, row.ID)
	if err != nil {
		row, rerr := s.Store.SetResearch(ctx, row.ID, "failed", "", err.Error())
		if rerr != nil {
			return rerr
		}
		rsFailed := port.ResearchStateFailed
		if _, cerr := s.Store.UpdateCard(ctx, card.ID, port.CardPatch{ResearchState: &rsFailed}); cerr != nil {
			s.Logf("core: failed to set card %d research_state to failed: %v", card.ID, cerr)
		}
		if nerr := s.notify(ctx, port.Notification{Kind: "research_failed", Res: &row, Text: err.Error()}); nerr != nil {
			s.Logf("core: notify research_failed: %v", nerr)
		}
		return err
	}
	row, err = s.Store.SetResearch(ctx, row.ID, "done", findings, "")
	if err != nil {
		return err
	}
	rsDone := port.ResearchStateDone
	patch := port.CardPatch{ResearchState: &rsDone}
	if card.Status == port.StatusInbox || card.Status == port.StatusReview || card.Status == "" {
		reviewStatus := port.StatusReview
		patch.Status = &reviewStatus
	}
	if _, cerr := s.Store.UpdateCard(ctx, card.ID, patch); cerr != nil {
		s.Logf("core: failed to set card %d to review: %v", card.ID, cerr)
	}
	latestCard, gerr := s.Store.GetCard(ctx, card.ID)
	if gerr != nil {
		latestCard = card
	}
	if nerr := s.notify(ctx, port.Notification{Kind: "research_done", Res: &row, Card: latestCard, Text: "Research complete"}); nerr != nil {
		s.Logf("core: notify research_done: %v", nerr)
	}
	if s.Webhook != nil {
		s.Webhook.Dispatch(ctx, webhook.EventResearchCompleted, row)
	}
	s.TriggerAutoExportOnResearchComplete(ctx, card.ID)
	return nil
}

// ErrNothingToReanalyze is returned when Retry has neither usable capture content nor a URL to fetch.
var ErrNothingToReanalyze = errors.New("nothing to re-analyze")

// ErrNoiseGateDiscarded is returned when the triage noise gate filters out engagement bait or hype.
var ErrNoiseGateDiscarded = port.ErrNoiseGateDiscarded

// NoiseGateError aliases the port.NoiseGateError error wrapper.
type NoiseGateError = port.NoiseGateError

func hasUsableContent(c port.Capture) bool {
	return strings.TrimSpace(c.Text) != "" ||
		strings.TrimSpace(c.Transcript) != "" ||
		strings.TrimSpace(c.ImageDigest) != "" ||
		strings.TrimSpace(c.Description) != ""
}

func fetchedFromCapture(c port.Capture, card port.Card) capture.Fetched {
	caption := c.Caption
	if caption == "" && card.SourceNote != "" && card.SourceNote != card.SourceURL {
		caption = card.SourceNote
	}
	url := c.SourceURL
	if url == "" {
		url = card.SourceURL
	}
	return capture.Fetched{
		Kind:        c.Kind,
		URL:         url,
		Title:       c.Title,
		Description: c.Description,
		Text:        c.Text,
		Caption:     caption,
		Transcript:  c.Transcript,
		ImageDigest: c.ImageDigest,
		CoverImage:  c.CoverImage,
		Notes:       c.Notes,
	}
}

// Retry loads the card's capture (or falls back to re-fetching its source URL),
// re-analyzes it, marks the failed card dismissed, and creates all cards from
// the analysis result linked to the same capture.
func (s *Service) Retry(ctx context.Context, cardID int64) ([]port.Card, error) {
	card, err := s.Store.GetCard(ctx, cardID)
	if err != nil {
		return nil, err
	}

	var cap port.Capture
	var hasCap bool
	if card.CaptureID != nil && *card.CaptureID > 0 && s.Store != nil {
		if c, err := s.Store.GetCapture(ctx, *card.CaptureID); err == nil {
			cap = c
			hasCap = true
		}
	}
	if !hasCap && card.SourceURL != "" && s.Store != nil {
		if c, err := s.Store.GetCaptureBySourceURL(ctx, card.SourceURL); err == nil {
			cap = c
			hasCap = true
		}
	}

	var fetched capture.Fetched
	var isInPlace bool
	if hasCap && hasUsableContent(cap) {
		fetched = fetchedFromCapture(cap, card)
	} else {
		targetURL := strings.TrimSpace(card.SourceURL)
		if targetURL == "" && hasCap {
			targetURL = strings.TrimSpace(cap.SourceURL)
		}
		if targetURL != "" {
			var share capture.Share
			if s.Fetcher != nil {
				share = s.Fetcher.Recognize(targetURL)
			} else {
				share = capture.Recognize(targetURL)
			}
			if share.Kind == "" && hasCap && cap.Kind != "" {
				share.Kind = cap.Kind
			}
			if share.Caption == "" {
				if hasCap && cap.Caption != "" {
					share.Caption = cap.Caption
				} else if card.SourceNote != "" && card.SourceNote != targetURL {
					share.Caption = card.SourceNote
				}
			}
			fetched = s.resolve(ctx, share)

			if hasCap && cap.ID > 0 && s.Store != nil {
				cap.Title = clipRunes(fetched.Title, 1000)
				cap.Description = clipRunes(fetched.Description, 5000)
				cap.Text = clipRunes(fetched.Text, 20000)
				cap.Caption = clipRunes(fetched.Caption, 5000)
				cap.Transcript = clipRunes(fetched.Transcript, 50000)
				cap.ImageDigest = clipRunes(fetched.ImageDigest, 5000)
				cap.Notes = fetched.Notes
				if fetched.Kind != "" {
					cap.Kind = fetched.Kind
				}
				if cap.SourceURL == "" {
					cap.SourceURL = targetURL
				}
				if updated, uerr := s.Store.UpdateCapture(ctx, cap); uerr == nil {
					cap = updated
				} else {
					s.Logf("core: update capture %d on retry: %v", cap.ID, uerr)
				}
			} else if s.Store != nil {
				capRecord, perr := s.persistCapture(ctx, share, fetched)
				if perr == nil {
					cap = capRecord
					hasCap = true
				} else if existingCap, gerr := s.Store.GetCaptureBySourceURL(ctx, targetURL); gerr == nil {
					cap = existingCap
					hasCap = true
					cap.Title = clipRunes(fetched.Title, 1000)
					cap.Description = clipRunes(fetched.Description, 5000)
					cap.Text = clipRunes(fetched.Text, 20000)
					cap.Caption = clipRunes(fetched.Caption, 5000)
					cap.Transcript = clipRunes(fetched.Transcript, 50000)
					cap.ImageDigest = clipRunes(fetched.ImageDigest, 5000)
					cap.Notes = fetched.Notes
					if updated, uerr := s.Store.UpdateCapture(ctx, cap); uerr == nil {
						cap = updated
					}
				}
			}
		} else if !hasCap {
			if strings.TrimSpace(card.Title) != "" || strings.TrimSpace(card.Summary) != "" || strings.TrimSpace(card.SourceNote) != "" {
				text := card.Summary
				if strings.TrimSpace(text) == "" {
					text = card.SourceNote
				}
				fetched = capture.Fetched{
					Kind:    capture.KindText,
					Title:   card.Title,
					Text:    text,
					Caption: card.SourceNote,
				}
				isInPlace = true
			} else {
				return nil, ErrNothingToReanalyze
			}
		} else {
			return nil, ErrNothingToReanalyze
		}
	}

	llmClient := s.clientFor(analyze.RoleTriage)
	if llmClient == nil {
		return nil, errors.New("core: no LLM client configured for triage")
	}
	var prof *port.UserProfile
	if s.Store != nil {
		if val, err := s.Store.GetSetting(ctx, "user_profile"); err == nil && strings.TrimSpace(val) != "" {
			var p port.UserProfile
			if json.Unmarshal([]byte(val), &p) == nil && !p.IsEmpty() {
				prof = &p
			}
		}
		if prof == nil || prof.Language == "" {
			if loc, err := s.Store.GetSetting(ctx, "interface_locale"); err == nil && strings.TrimSpace(loc) != "" {
				if prof == nil {
					prof = &port.UserProfile{}
				}
				prof.Language = port.LocaleToLanguageName(strings.TrimSpace(loc))
			}
		}
	}
	if s.Store != nil {
		if types, err := s.Store.GetCardTypes(ctx); err == nil && len(types) > 0 {
			ctx = analyze.WithCardTypes(ctx, types)
		}
	}
	res, err := llmClient.Analyze(ctx, fetched, prof)
	if err != nil {
		s.Logf("core: retry analyze card %d: %v", cardID, err)
		return nil, err
	}
	if res.Discarded || (len(res.Cards) == 0 && res.DiscardReason != "") {
		return nil, ErrNoiseGateDiscarded
	}
	if len(res.Cards) == 0 {
		return []port.Card{}, nil
	}

	if isInPlace {
		idea := res.Cards[0]
		firstCard := cardFromIdea(idea, res, card.SourceURL, card.SourceNote)
		falseVal := false
		patch := port.CardPatch{
			TLDR:             &firstCard.TLDR,
			WhyCare:          &firstCard.WhyCare,
			ExecutiveSummary: &firstCard.ExecutiveSummary,
			ValueProposition: &firstCard.ValueProposition,
			Claims:           &firstCard.Claims,
			OpenQuestions:    &firstCard.OpenQuestions,
			Signals:          &firstCard.Signals,
			Worthiness:       &firstCard.Worthiness,
			References:       &firstCard.References,
			AnalysisFailed:   &falseVal,
		}
		if firstCard.Horizon != "" {
			patch.Horizon = &firstCard.Horizon
		}
		updated, err := s.Store.UpdateCard(ctx, cardID, patch)
		if err != nil {
			return nil, err
		}
		if s.Webhook != nil {
			s.Webhook.Dispatch(ctx, webhook.EventCardUpdated, updated)
		}
		if nerr := s.notify(ctx, port.Notification{Kind: "done", Card: updated}); nerr != nil {
			s.Logf("core: notify retry done: %v", nerr)
		}
		return []port.Card{updated}, nil
	}

	dismissed := port.StatusDismissed
	emptyURL := ""
	dismissPatch := port.CardPatch{Status: &dismissed}
	if card.SourceURL != "" {
		dismissPatch.SourceURL = &emptyURL
	}
	if cap.ID > 0 {
		dismissPatch.CaptureID = &cap.ID
	}
	if _, err := s.Store.UpdateCard(ctx, cardID, dismissPatch); err != nil {
		s.Logf("core: dismiss original failed card %d: %v", cardID, err)
	}

	var capID *int64
	if cap.ID > 0 {
		cID := cap.ID
		capID = &cID
	} else if card.CaptureID != nil {
		capID = card.CaptureID
	}

	var createdCards []port.Card
	for _, idea := range res.Cards {
		url := firstURL(fetched, idea.Links, idea.References)
		if url == "" {
			url = card.SourceURL
		}
		note := fetched.Caption
		if note == "" {
			note = card.SourceNote
		}
		newCard := cardFromIdea(idea, res, url, note)
		newCard.CaptureID = capID
		// Keep the cover: prefer the (re)fetched cover, then the stored capture
		// cover, then the original card's cover (which may be user-edited).
		cover := urlnorm.NormalizeCoverImageURL(fetched.CoverImage, url)
		if cover == "" && hasCap {
			cover = cap.CoverImage
		}
		if cover == "" {
			cover = card.CoverImage
		}
		newCard.CoverImage = cover
		created, err := s.Store.CreateCard(ctx, newCard)
		if err != nil {
			if len(createdCards) == 0 && card.SourceURL != "" {
				_, _ = s.Store.UpdateCard(ctx, cardID, port.CardPatch{Status: &card.Status, SourceURL: &card.SourceURL})
			}
			return createdCards, err
		}
		createdCards = append(createdCards, created)
		if s.Webhook != nil {
			s.Webhook.Dispatch(ctx, webhook.EventCardCreated, created)
		}
		if nerr := s.notify(ctx, port.Notification{Kind: "done", Card: created}); nerr != nil {
			s.Logf("core: notify retry done: %v", nerr)
		}
	}
	return createdCards, nil
}

// ReanalyzeCard performs a non-destructive reanalysis of a card's briefing
// using the triage model, updating AI-synthesized fields in place while strictly
// preserving user-owned state (Status, Horizon, user Tags, CompletedActions,
// Comments, and existing Research state).
func (s *Service) ReanalyzeCard(ctx context.Context, id int64) (*port.Card, error) {
	if s.Store == nil {
		return nil, errors.New("core: no store configured")
	}
	card, err := s.Store.GetCard(ctx, id)
	if err != nil {
		return nil, err
	}

	var fetched capture.Fetched
	var hasCap bool
	if card.CaptureID != nil && *card.CaptureID > 0 {
		if c, err := s.Store.GetCapture(ctx, *card.CaptureID); err == nil {
			fetched = fetchedFromCapture(c, card)
			hasCap = true
		}
	}
	if !hasCap {
		text := card.Summary
		if strings.TrimSpace(text) == "" {
			text = card.SourceNote
		}
		fetched = capture.Fetched{
			Kind:    capture.KindText,
			Title:   card.Title,
			Caption: card.SourceNote,
			URL:     card.SourceURL,
			Text:    text,
		}
	}

	var prof *port.UserProfile
	if val, err := s.Store.GetSetting(ctx, "user_profile"); err == nil && strings.TrimSpace(val) != "" {
		var p port.UserProfile
		if json.Unmarshal([]byte(val), &p) == nil && !p.IsEmpty() {
			prof = &p
		}
	}
	if prof == nil || prof.Language == "" {
		if loc, err := s.Store.GetSetting(ctx, "interface_locale"); err == nil && strings.TrimSpace(loc) != "" {
			if prof == nil {
				prof = &port.UserProfile{}
			}
			prof.Language = port.LocaleToLanguageName(strings.TrimSpace(loc))
		}
	}
	if types, err := s.Store.GetCardTypes(ctx); err == nil && len(types) > 0 {
		ctx = analyze.WithCardTypes(ctx, types)
	}

	llmClient := s.clientFor(analyze.RoleTriage)
	if llmClient == nil {
		return nil, errors.New("core: no LLM client configured for triage")
	}
	res, err := llmClient.Analyze(ctx, fetched, prof)
	if err != nil {
		s.Logf("core: reanalyze card %d: %v", id, err)
		return nil, err
	}
	if res.Discarded || (len(res.Cards) == 0 && res.DiscardReason != "") {
		return nil, ErrNoiseGateDiscarded
	}
	if len(res.Cards) == 0 {
		return nil, errors.New("core: reanalyze yielded no cards")
	}

	idea := res.Cards[0]
	firstCard := cardFromIdea(idea, res, card.SourceURL, card.SourceNote)

	title := firstCard.Title
	if strings.TrimSpace(title) == "" {
		title = card.Title
	}
	summary := firstCard.Summary
	if strings.TrimSpace(summary) == "" {
		summary = firstCard.TLDR
	}
	suggestedHorizon := idea.Horizon
	suggestedTags := idea.Tags
	if suggestedTags == nil {
		suggestedTags = []string{}
	}
	actionsSource := "triage"
	falseVal := false

	patch := port.CardPatch{
		Title:            &title,
		Summary:          &summary,
		ExecutiveSummary: &firstCard.ExecutiveSummary,
		ValueProposition: &firstCard.ValueProposition,
		TLDR:             &firstCard.TLDR,
		WhyCare:          &firstCard.WhyCare,
		Claims:           &firstCard.Claims,
		OpenQuestions:    &firstCard.OpenQuestions,
		Worthiness:       &firstCard.Worthiness,
		Signals:          &firstCard.Signals,
		References:       &firstCard.References,
		SuggestedHorizon: &suggestedHorizon,
		SuggestedTags:    &suggestedTags,
		ProposedActions:  &firstCard.ProposedActions,
		ActionsSource:    &actionsSource,
		AnalysisFailed:   &falseVal,
	}

	updated, err := s.Store.UpdateCard(ctx, id, patch)
	if err != nil {
		return nil, err
	}
	if s.Webhook != nil {
		s.Webhook.Dispatch(ctx, webhook.EventCardUpdated, updated)
	}
	return &updated, nil
}

// ForceCapture loads a capture by ID, generates a fallback card in StatusInbox
// (bypassing the noise gate), persists the card, and returns it.
func (s *Service) ForceCapture(ctx context.Context, captureID int64) (*port.Card, error) {
	if s.Store == nil {
		return nil, errors.New("core: no store configured")
	}
	cap, err := s.Store.GetCapture(ctx, captureID)
	if err != nil {
		return nil, err
	}
	if cap.SourceURL != "" {
		if existing, err := s.Store.GetCardBySourceURL(ctx, cap.SourceURL); err == nil {
			return &existing, nil
		}
	}

	title := strings.TrimSpace(cap.Title)
	if title == "" {
		if cap.SourceURL != "" {
			title = cap.SourceURL
		} else {
			title = "Captured content"
		}
	}
	summary := strings.TrimSpace(cap.Description)
	if summary == "" {
		summary = strings.TrimSpace(cap.Text)
	}
	if summary == "" {
		summary = strings.TrimSpace(cap.Caption)
	}
	if summary == "" {
		summary = strings.TrimSpace(cap.ImageDigest)
	}
	if summary == "" {
		summary = "Manual capture override"
	}
	if len([]rune(summary)) > 1000 {
		summary = string([]rune(summary)[:1000])
	}

	cardType := port.CardTypeIdea
	switch cap.Kind {
	case capture.KindImage:
		cardType = port.CardTypeOther
	case capture.KindVideo:
		cardType = port.CardTypeVideo
	case capture.KindLink:
		cardType = port.CardTypeArticle
	}

	cID := captureID
	card := port.Card{
		CaptureID:        &cID,
		Title:            title,
		Summary:          summary,
		TLDR:             summary,
		WhyCare:          "User kept capture despite noise gate filter.",
		Status:           port.StatusInbox,
		Horizon:          port.HorizonShortTerm,
		SourceURL:        cap.SourceURL,
		SourceNote:       cap.Caption,
		CoverImage:       cap.CoverImage,
		Type:             cardType,
		Tags:             []string{},
		References:       []port.Reference{},
		Claims:           []string{},
		OpenQuestions:    []string{},
		Signals:          port.Signals{Extraction: "full", SourceQuality: "unknown"},
		Worthiness:       port.Worthiness{Level: "medium", Reason: "User override"},
		ExecutiveSummary: summary,
		ValueProposition: "User kept capture despite noise gate filter.",
		ProposedActions:  []string{},
		SourceChannel:    cap.SourceChannel,
	}

	created, err := s.Store.CreateCard(ctx, card)
	if err != nil {
		return nil, err
	}
	if s.Webhook != nil {
		s.Webhook.Dispatch(ctx, webhook.EventCardCreated, created)
	}
	return &created, nil
}

// resolve turns a share into a Fetched. Link and text shares go through the
// fetcher; media shares are read locally. Nothing here fails hard — every
// unreadable input becomes a Note so a card is still produced.
func (s *Service) resolve(ctx context.Context, share capture.Share) capture.Fetched {
	switch share.Kind {
	case capture.KindText, capture.KindLink:
		f := s.fetchContent(share)
		f.Kind = share.Kind
		if share.Kind == capture.KindLink {
			if f.Transcript == "" {
				if tr := s.Fetcher.Subtitles(share); tr != "" {
					f.Transcript = tr
				} else if isVideoHost(f.URL) {
					f.Notes = append(f.Notes, "no transcript available")
				}
			}
			var imageFiles []capture.File
			for _, file := range f.Files {
				if strings.HasPrefix(strings.ToLower(file.Mime), "image/") || capture.KindForMime(file.Mime) == capture.KindImage {
					imageFiles = append(imageFiles, file)
				}
			}
			if len(imageFiles) == 0 {
				for _, file := range share.Files {
					if strings.HasPrefix(strings.ToLower(file.Mime), "image/") || capture.KindForMime(file.Mime) == capture.KindImage {
						imageFiles = append(imageFiles, file)
					}
				}
			}
			if len(imageFiles) > 10 {
				imageFiles = imageFiles[:10]
			}
			if len(imageFiles) > 0 && f.ImageDigest == "" {
				digest, notes := s.describeImages(ctx, imageFiles)
				if digest != "" {
					f.ImageDigest = digest
				}
				if len(notes) > 0 {
					f.Notes = append(f.Notes, notes...)
				}
			}
		}
		return f
	default:
		return s.resolveMedia(ctx, share)
	}
}

// describeImages reads a list of image files (up to 10) with the vision model and formats slide digests.
func (s *Service) describeImages(ctx context.Context, files []capture.File) (string, []string) {
	if len(files) == 0 {
		return "", nil
	}
	describer := s.describerForVision()
	if describer == nil {
		return "", []string{"image unreadable"}
	}
	var digests []string
	for _, file := range files {
		digest, err := describer.Describe(ctx, file, "")
		if err != nil {
			s.Logf("core: vision %s: %v", file.Name, err)
			continue
		}
		digest = strings.TrimSpace(digest)
		if digest != "" {
			digests = append(digests, digest)
		}
	}
	if len(digests) == 0 {
		return "", []string{"image unreadable"}
	}
	if len(digests) == 1 {
		return digests[0], nil
	}
	var b strings.Builder
	for i, d := range digests {
		if i > 0 {
			b.WriteString("\n\n")
		}
		fmt.Fprintf(&b, "[Slide %d of %d]: %s", i+1, len(digests), d)
	}
	return b.String(), nil
}

// resolveMedia reads image, audio, video, and file payloads.
func (s *Service) resolveMedia(ctx context.Context, share capture.Share) capture.Fetched {
	f := capture.Fetched{
		Kind:    share.Kind,
		URL:     share.URL,
		Caption: share.Caption,
	}
	if len(share.Files) == 0 {
		f.Notes = append(f.Notes, "no file content received")
		return f
	}
	file := share.Files[0]
	f.Title = file.Name

	if f.URL == "" {
		if name := s.persistUpload(file); name != "" {
			f.URL = "/api/v1/media/" + name
		}
	}

	if share.Kind == capture.KindImage {
		var imageFiles []capture.File
		for _, fl := range share.Files {
			if strings.HasPrefix(strings.ToLower(fl.Mime), "image/") || capture.KindForMime(fl.Mime) == capture.KindImage {
				imageFiles = append(imageFiles, fl)
			}
		}
		if len(imageFiles) == 0 && len(share.Files) > 0 {
			imageFiles = []capture.File{share.Files[0]}
		}
		if len(imageFiles) > 10 {
			imageFiles = imageFiles[:10]
		}
		digest, notes := s.describeImages(ctx, imageFiles)
		if digest != "" {
			f.ImageDigest = digest
		}
		if len(notes) > 0 {
			f.Notes = append(f.Notes, notes...)
		}
		return f
	}

	if share.Kind == capture.KindVideo {
		audio, err := s.extractAudio(ctx, file)
		if err != nil {
			s.Logf("core: extract audio %s: %v", file.Name, err)
			f.Notes = append(f.Notes, "video: audio extraction unavailable")
			return f
		}
		if tr, terr := s.transcribe(ctx, audio); terr == nil && tr != "" {
			f.Transcript = tr
			return f
		} else if terr != nil {
			s.Logf("core: transcribe %s: %v", file.Name, terr)
		}
		f.Notes = append(f.Notes, "audio not transcribed")
		return f
	}

	if share.Kind == capture.KindAudio {
		tr, err := s.transcribe(ctx, file)
		if err != nil {
			s.Logf("core: transcribe %s: %v", file.Name, err)
			f.Notes = append(f.Notes, "audio not transcribed")
			return f
		}
		if tr == "" {
			f.Notes = append(f.Notes, "audio not transcribed")
			return f
		}
		f.Transcript = tr
		return f
	}

	// KindFile: read text-like content, otherwise record the filename only.
	if txt, ok := readTextFile(file); ok {
		f.Text = txt
		return f
	}
	if file.Mime == "application/pdf" {
		f.Notes = append(f.Notes, "pdf: text not extracted")
	} else {
		f.Notes = append(f.Notes, "file: content not extractable")
	}
	return f
}

// isVideoHost reports whether a URL points at a platform that has subtitles
// worth asking for.
func isVideoHost(raw string) bool {
	low := strings.ToLower(raw)
	return strings.Contains(low, "youtube.com") || strings.Contains(low, "youtu.be")
}

func (s *Service) transcribe(ctx context.Context, f capture.File) (string, error) {
	if s.ASR == nil {
		return "", nil
	}
	return s.ASR.Transcribe(ctx, f)
}

// extractAudio converts a video file to 16kHz mono wav via ffmpeg. Returns
// an error when ffmpeg is unavailable, which the caller turns into a Note.
func (s *Service) extractAudio(ctx context.Context, in capture.File) (capture.File, error) {
	if s.FFmpegBin == "" {
		return capture.File{}, fmt.Errorf("core: ffmpeg not installed")
	}
	tmp, err := os.CreateTemp("", "sparkkeep-audio-*.wav")
	if err != nil {
		return capture.File{}, err
	}
	defer os.Remove(tmp.Name())
	tmp.Close()
	cmd := exec.CommandContext(ctx, s.FFmpegBin,
		"-i", "pipe:0", "-vn", "-ac", "1", "-ar", "16000", "-f", "wav", tmp.Name())
	cmd.Stdin = bytes.NewReader(in.Data)
	if out, err := cmd.CombinedOutput(); err != nil {
		return capture.File{}, fmt.Errorf("core: ffmpeg: %w: %s", err, clipText(string(out), 200))
	}
	wav, err := os.ReadFile(tmp.Name())
	if err != nil {
		return capture.File{}, err
	}
	return capture.File{Name: "audio.wav", Mime: "audio/wav", Data: wav}, nil
}

func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func clipText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// readTextFile returns file contents when the mime is text-like. HTML is
// stripped so a saved web page reads as prose.
func readTextFile(f capture.File) (string, bool) {
	m := strings.ToLower(f.Mime)
	if !strings.HasPrefix(m, "text/") && m != "application/json" && m != "application/xml" {
		return "", false
	}
	s := strings.TrimSpace(string(f.Data))
	if strings.Contains(m, "html") {
		s = strings.TrimSpace(stripHTML(s))
	}
	runes := []rune(s)
	if len(runes) > 4000 {
		s = string(runes[:4000])
	}
	return s, s != ""
}

func stripHTML(s string) string {
	s = scriptStyleRe.ReplaceAllString(s, " ")
	return tagStripRe.ReplaceAllString(s, "")
}

// persistUpload stores f under UploadDir named by its content hash and
// returns the filename, or "" when storage is unavailable. Storage is
// best-effort: capture must not fail because a directory is missing.
func (s *Service) persistUpload(f capture.File) string {
	if s.UploadDir == "" || len(f.Data) == 0 {
		return ""
	}
	if err := os.MkdirAll(s.UploadDir, 0o755); err != nil {
		s.Logf("core: mkdir uploads: %v", err)
		return ""
	}
	sum := sha256.Sum256(f.Data)
	ext := strings.ToLower(filepath.Ext(f.Name))
	if ext == "" || len(ext) > 8 {
		ext = ""
	}
	name := hex.EncodeToString(sum[:])[:16] + ext
	if err := os.WriteFile(filepath.Join(s.UploadDir, name), f.Data, 0o644); err != nil {
		s.Logf("core: write upload: %v", err)
		return ""
	}
	return name
}

// PurgeOldUploads removes files in UploadDir exceeding UploadMaxAgeDays or total size UploadMaxSizeMB.
func (s *Service) PurgeOldUploads(ctx context.Context) error {
	if s.UploadDir == "" {
		return nil
	}
	entries, err := os.ReadDir(s.UploadDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	type fileMeta struct {
		path    string
		size    int64
		modTime time.Time
	}
	var files []fileMeta
	var totalSize int64

	now := s.now()
	maxAge := time.Duration(s.Config.UploadMaxAgeDays) * 24 * time.Hour

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		filePath := filepath.Join(s.UploadDir, entry.Name())
		if maxAge > 0 && now.Sub(info.ModTime()) > maxAge {
			_ = os.Remove(filePath)
			continue
		}
		files = append(files, fileMeta{
			path:    filePath,
			size:    info.Size(),
			modTime: info.ModTime(),
		})
		totalSize += info.Size()
	}

	maxSizeBytes := int64(s.Config.UploadMaxSizeMB) * 1024 * 1024
	if maxSizeBytes > 0 && totalSize > maxSizeBytes {
		sort.Slice(files, func(i, j int) bool {
			return files[i].modTime.Before(files[j].modTime)
		})
		for _, f := range files {
			if totalSize <= maxSizeBytes {
				break
			}
			if err := os.Remove(f.path); err == nil {
				totalSize -= f.size
			}
		}
	}
	return nil
}

// failCard stores the "analysis failed, see source / retry" card. It is the
// LLM-failure degradation path and never returns a hard error to Capture.
func (s *Service) failCard(ctx context.Context, fetched capture.Fetched, raw string, captureID int64) ([]int64, error) {
	var capID *int64
	if captureID > 0 {
		capID = &captureID
	} else if s.Store != nil {
		sourceURL := ""
		if fetched.Kind == capture.KindLink || strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
			sourceURL = strings.TrimSpace(raw)
		}
		capRecord := port.Capture{
			Kind:             fetched.Kind,
			SourceURL:        sourceURL,
			NormalizedURL:    urlnorm.Normalize(sourceURL),
			Title:            clipRunes(fetched.Title, 1000),
			Description:      clipRunes(fetched.Description, 5000),
			Text:             clipRunes(fetched.Text, 50000),
			Caption:          clipRunes(fetched.Caption, 5000),
			Transcript:       clipRunes(fetched.Transcript, 50000),
			ImageDigest:      clipRunes(fetched.ImageDigest, 5000),
			CoverImage:       fetched.CoverImage,
			ArticleHTML:      fetched.ArticleHTML,
			ArticleTruncated: fetched.ArticleTruncated,
			Notes:            fetched.Notes,
		}
		if c, err := s.Store.CreateCapture(ctx, capRecord); err == nil {
			capID = &c.ID
		}
	}
	card := port.Card{
		CaptureID:      capID,
		Title:          "Analysis failed",
		Summary:        "Analysis failed, see source.",
		Status:         port.StatusInbox,
		SourceURL:      fetched.URL,
		SourceNote:     raw,
		CoverImage:     fetched.CoverImage,
		AnalysisFailed: true,
	}
	created, err := s.Store.CreateCard(ctx, card)
	if err != nil {
		return nil, err
	}
	if nerr := s.notify(ctx, port.Notification{Kind: "analysis_failed", Card: created}); nerr != nil {
		s.Logf("core: notify analysis_failed: %v", nerr)
	}
	return []int64{created.ID}, nil
}

// fetchContent implements the capture branch: links get media metadata and
// fall back to a plain fetch when the metadata came back empty; text shares
// go straight through Fetch (which returns just the caption).
func (s *Service) fetchContent(share capture.Share) capture.Fetched {
	var f capture.Fetched
	clipped := strings.TrimSpace(share.ArticleHTML)
	if clipped != "" {
		clean, truncated := sanitizehtml.SanitizeAndTruncate(clipped, sanitizehtml.DefaultMaxBytes)
		plain := sanitizehtml.PlainText(clean)
		f = capture.Fetched{
			Kind:             share.Kind,
			URL:              share.URL,
			Title:            strings.TrimSpace(share.Title),
			Text:             plain,
			Caption:          share.Caption,
			CoverImage:       urlnorm.NormalizeCoverImageURL(share.CoverImage, share.URL),
			ArticleHTML:      clean,
			ArticleTruncated: truncated || share.ArticleTruncated,
		}
		if f.Title == "" {
			// Fall back to lightweight metadata for title when the clipper omitted it.
			meta := s.Fetcher.MediaMeta(share)
			if meta.Title != "" {
				f.Title = meta.Title
			}
			if meta.Description != "" {
				f.Description = meta.Description
			}
		}
		return f
	}
	switch share.Kind {
	case capture.KindLink:
		f = s.Fetcher.MediaMeta(share)
		if strings.TrimSpace(f.Description) == "" && strings.TrimSpace(f.Text) == "" {
			if fetched := s.Fetcher.Fetch(share); fetched.Err == nil {
				f = mergeFetched(f, fetched)
			}
		}
	case capture.KindText:
		f = s.Fetcher.Fetch(share)
	}
	if f.Caption == "" {
		f.Caption = share.Caption
	}
	if share.Title != "" && f.Title == "" {
		f.Title = share.Title
	}
	if shareCover := urlnorm.NormalizeCoverImageURL(share.CoverImage, share.URL); shareCover != "" {
		f.CoverImage = shareCover
	} else {
		f.CoverImage = urlnorm.NormalizeCoverImageURL(f.CoverImage, share.URL)
	}
	return f
}

// mergeFetched copies non-empty fields of b into a (URL, title, description,
// text, caption, Transcript, ImageDigest, Kind) and appends b.Notes to a.Notes
// (unioning warnings from both sources). Used to layer a plain fetch over
// empty media metadata.
func mergeFetched(a, b capture.Fetched) capture.Fetched {
	if b.URL != "" {
		a.URL = b.URL
	}
	if b.Title != "" {
		a.Title = b.Title
	}
	if b.Description != "" {
		a.Description = b.Description
	}
	if b.Text != "" {
		a.Text = b.Text
	}
	if b.Caption != "" {
		a.Caption = b.Caption
	}
	if b.CoverImage != "" {
		a.CoverImage = b.CoverImage
	}
	if b.Transcript != "" {
		a.Transcript = b.Transcript
	}
	if b.ImageDigest != "" {
		a.ImageDigest = b.ImageDigest
	}
	if b.Kind != "" {
		a.Kind = b.Kind
	}
	if len(b.Files) > 0 {
		a.Files = b.Files
	}
	if len(b.Notes) > 0 {
		a.Notes = append(a.Notes, b.Notes...)
	}
	return a
}

// firstURL is the card's SourceURL: the fetched URL, else the first idea
// link or reference URL reported.
func firstURL(fetched capture.Fetched, links []string, refs []port.Reference) string {
	if fetched.URL != "" {
		return fetched.URL
	}
	for _, l := range links {
		if strings.TrimSpace(l) != "" {
			return l
		}
	}
	for _, r := range refs {
		if strings.TrimSpace(r.URL) != "" {
			return r.URL
		}
	}
	return ""
}

// notify is a nil-safe Notify so a Service without an attached channel is a
// no-op instead of a panic.
func (s *Service) notify(ctx context.Context, n port.Notification) error {
	if s.Hub != nil {
		return s.Hub.Notify(ctx, n)
	}
	if s.Channel != nil {
		return s.Channel.Notify(ctx, n)
	}
	return nil
}

// BuildCardExport fetches a card by ID and attaches its latest completed research dossier if present.
func (s *Service) BuildCardExport(ctx context.Context, cardID int64) (port.CardExport, error) {
	if s.Store == nil {
		return port.CardExport{}, errors.New("core: store is not initialized")
	}
	card, err := s.Store.GetCard(ctx, cardID)
	if err != nil {
		return port.CardExport{}, err
	}

	var latestDone *port.Research
	history, err := s.Store.ListResearchByCard(ctx, cardID)
	if err == nil && len(history) > 0 {
		for i := len(history) - 1; i >= 0; i-- {
			if history[i].Status == port.ResearchStateDone || history[i].Status == "done" {
				latestDone = &history[i]
				break
			}
		}
	}

	locale := "en"
	if loc, err := s.Store.GetSetting(ctx, "interface_locale"); err == nil && strings.TrimSpace(loc) != "" {
		locale = strings.TrimSpace(loc)
	}

	return port.CardExport{
		Card:     card,
		Research: latestDone,
		Locale:   locale,
	}, nil
}

// BuildLibraryExports retrieves all non-shelved cards bundled with their latest completed research dossiers.
func (s *Service) BuildLibraryExports(ctx context.Context) ([]port.CardExport, error) {
	if s.Store == nil {
		return nil, errors.New("core: store is not initialized")
	}
	cards, err := s.Store.ListCards(ctx, port.CardFilter{Limit: 100000})
	if err != nil {
		return nil, err
	}

	locale := "en"
	if loc, err := s.Store.GetSetting(ctx, "interface_locale"); err == nil && strings.TrimSpace(loc) != "" {
		locale = strings.TrimSpace(loc)
	}

	var exports []port.CardExport
	for _, c := range cards {
		if c.Status == port.StatusShelved {
			continue
		}
		var latestDone *port.Research
		history, _ := s.Store.ListResearchByCard(ctx, c.ID)
		for i := len(history) - 1; i >= 0; i-- {
			if history[i].Status == port.ResearchStateDone || history[i].Status == "done" {
				latestDone = &history[i]
				break
			}
		}
		exports = append(exports, port.CardExport{
			Card:     c,
			Research: latestDone,
			Locale:   locale,
		})
	}
	return exports, nil
}

// GetObsidianVaultDir resolves the effective Obsidian vault directory from override, settings, or system default.
func (s *Service) GetObsidianVaultDir(ctx context.Context, override string) (string, error) {
	if strings.TrimSpace(override) != "" {
		return strings.TrimSpace(override), nil
	}
	if s.Store != nil {
		if val, err := s.Store.GetSetting(ctx, "obsidian_vault_path"); err == nil && strings.TrimSpace(val) != "" {
			return strings.TrimSpace(val), nil
		}
	}
	uploadDir := s.UploadDir
	if uploadDir == "" && s.Config.UploadDir != "" {
		uploadDir = s.Config.UploadDir
	}
	if uploadDir != "" {
		return filepath.Join(uploadDir, "obsidian_vault"), nil
	}
	return "./data/obsidian_vault", nil
}

// ExportCardToSink pushes a single card bundle to the specified knowledge sink.
func (s *Service) ExportCardToSink(ctx context.Context, sink string, cardID int64) error {
	switch sink {
	case port.SinkObsidian:
		vaultDir, err := s.GetObsidianVaultDir(ctx, "")
		if err != nil {
			return err
		}
		exp, err := s.BuildCardExport(ctx, cardID)
		if err != nil {
			return err
		}
		_, err = obsidian.SyncCardExport(vaultDir, exp)
		return err
	case port.SinkJoplin:
		modeStr, _ := s.Store.GetSetting(ctx, "joplin_mode")
		baseURL, _ := s.Store.GetSetting(ctx, "joplin_base_url")
		token, _ := s.Store.GetSetting(ctx, "joplin_token")
		email, _ := s.Store.GetSetting(ctx, "joplin_email")
		password, _ := s.Store.GetSetting(ctx, "joplin_password")
		loc, _ := s.Store.GetSetting(ctx, "interface_locale")

		mode := joplin.ModeServer
		if modeStr == "clipper" {
			mode = joplin.ModeClipper
		}
		if baseURL == "" {
			if mode == joplin.ModeClipper {
				baseURL = "http://127.0.0.1:41184"
			} else {
				return fmt.Errorf("joplin: base_url required")
			}
		}

		client := joplin.NewClient(joplin.Config{
			Mode:     mode,
			BaseURL:  baseURL,
			Token:    token,
			Email:    email,
			Password: password,
			Locale:   loc,
		})

		if _, err := client.EnsureNotebook(ctx); err != nil {
			return err
		}

		exp, err := s.BuildCardExport(ctx, cardID)
		if err != nil {
			return err
		}
		_, err = client.UpsertCardExport(ctx, exp)
		return err
	case port.SinkNotion:
		token, _ := s.Store.GetSetting(ctx, "notion_token")
		dbID, _ := s.Store.GetSetting(ctx, "notion_database_id")
		loc, _ := s.Store.GetSetting(ctx, "interface_locale")
		if token == "" || dbID == "" {
			return fmt.Errorf("notion: token and database_id required")
		}
		client := notion.NewClient(notion.Config{Token: token, DatabaseID: dbID, Locale: loc})
		if err := client.EnsureDatabaseSchema(ctx); err != nil {
			return err
		}
		exp, err := s.BuildCardExport(ctx, cardID)
		if err != nil {
			return err
		}
		_, err = client.UpsertCardExport(ctx, exp)
		return err
	default:
		return fmt.Errorf("unsupported sink: %s", sink)
	}
}

// ExportLibraryToSink bulk exports all active non-shelved cards to the specified knowledge sink.
func (s *Service) ExportLibraryToSink(ctx context.Context, sink string, overrideVault string) (int, error) {
	switch sink {
	case port.SinkObsidian:
		vaultDir, err := s.GetObsidianVaultDir(ctx, overrideVault)
		if err != nil {
			return 0, err
		}
		exports, err := s.BuildLibraryExports(ctx)
		if err != nil {
			return 0, err
		}
		paths, err := obsidian.SyncCardExports(vaultDir, exports)
		return len(paths), err
	case port.SinkJoplin:
		modeStr, _ := s.Store.GetSetting(ctx, "joplin_mode")
		baseURL, _ := s.Store.GetSetting(ctx, "joplin_base_url")
		token, _ := s.Store.GetSetting(ctx, "joplin_token")
		email, _ := s.Store.GetSetting(ctx, "joplin_email")
		password, _ := s.Store.GetSetting(ctx, "joplin_password")
		loc, _ := s.Store.GetSetting(ctx, "interface_locale")

		mode := joplin.ModeServer
		if modeStr == "clipper" {
			mode = joplin.ModeClipper
		}
		if baseURL == "" {
			if mode == joplin.ModeClipper {
				baseURL = "http://127.0.0.1:41184"
			} else {
				return 0, fmt.Errorf("joplin: base_url required")
			}
		}

		client := joplin.NewClient(joplin.Config{
			Mode:     mode,
			BaseURL:  baseURL,
			Token:    token,
			Email:    email,
			Password: password,
			Locale:   loc,
		})

		if _, err := client.EnsureNotebook(ctx); err != nil {
			return 0, err
		}

		exports, err := s.BuildLibraryExports(ctx)
		if err != nil {
			return 0, err
		}

		count := 0
		for _, exp := range exports {
			if _, err := client.UpsertCardExport(ctx, exp); err != nil {
				return count, err
			}
			count++
		}
		return count, nil
	case port.SinkNotion:
		token, _ := s.Store.GetSetting(ctx, "notion_token")
		dbID, _ := s.Store.GetSetting(ctx, "notion_database_id")
		loc, _ := s.Store.GetSetting(ctx, "interface_locale")
		if token == "" || dbID == "" {
			return 0, fmt.Errorf("notion: token and database_id required")
		}
		client := notion.NewClient(notion.Config{Token: token, DatabaseID: dbID, Locale: loc})
		if err := client.EnsureDatabaseSchema(ctx); err != nil {
			return 0, err
		}
		exports, err := s.BuildLibraryExports(ctx)
		if err != nil {
			return 0, err
		}
		count := 0
		for _, exp := range exports {
			if _, err := client.UpsertCardExport(ctx, exp); err != nil {
				return count, err
			}
			count++
		}
		return count, nil
	default:
		return 0, fmt.Errorf("unsupported sink: %s", sink)
	}
}

// TestSinkConnection tests accessibility and write permissions for a knowledge sink.
func (s *Service) TestSinkConnection(ctx context.Context, sink string, overrideVault string) (port.SinkTestResult, error) {
	switch sink {
	case port.SinkObsidian:
		vaultDir, err := s.GetObsidianVaultDir(ctx, overrideVault)
		if err != nil {
			return port.SinkTestResult{
				Success: false,
				Message: fmt.Sprintf("Failed to resolve vault directory: %v", err),
			}, nil
		}
		if err := obsidian.TestVaultDirectory(vaultDir); err != nil {
			return port.SinkTestResult{
				Success: false,
				Message: err.Error(),
				Details: map[string]any{"vault_path": vaultDir},
			}, nil
		}
		return port.SinkTestResult{
			Success: true,
			Message: fmt.Sprintf("Obsidian vault directory %q is accessible and writable", vaultDir),
			Details: map[string]any{"vault_path": vaultDir},
		}, nil
	case port.SinkJoplin:
		modeStr, _ := s.Store.GetSetting(ctx, "joplin_mode")
		baseURL, _ := s.Store.GetSetting(ctx, "joplin_base_url")
		token, _ := s.Store.GetSetting(ctx, "joplin_token")
		email, _ := s.Store.GetSetting(ctx, "joplin_email")
		password, _ := s.Store.GetSetting(ctx, "joplin_password")

		mode := joplin.ModeServer
		if modeStr == "clipper" {
			mode = joplin.ModeClipper
		}
		if baseURL == "" {
			if mode == joplin.ModeClipper {
				baseURL = "http://127.0.0.1:41184"
			} else {
				return port.SinkTestResult{
					Success: false,
					Message: "joplin: base_url required for server mode",
				}, nil
			}
		}

		client := joplin.NewClient(joplin.Config{
			Mode:     mode,
			BaseURL:  baseURL,
			Token:    token,
			Email:    email,
			Password: password,
		})

		return client.TestConnection(ctx)
	case port.SinkNotion:
		token, _ := s.Store.GetSetting(ctx, "notion_token")
		dbID, _ := s.Store.GetSetting(ctx, "notion_database_id")
		if token == "" || dbID == "" {
			return port.SinkTestResult{
				Success: false,
				Message: "notion: token and database_id required",
			}, nil
		}
		client := notion.NewClient(notion.Config{Token: token, DatabaseID: dbID})
		return client.TestConnection(ctx)
	default:
		return port.SinkTestResult{
			Success: false,
			Message: fmt.Sprintf("unsupported sink: %s", sink),
		}, nil
	}
}

// GetOutboxFeedToken returns the plaintext feed token, generating one if it doesn't exist
func (s *Service) GetOutboxFeedToken(ctx context.Context) (string, error) {
	if s.Store == nil {
		return "", errors.New("core: store is not initialized")
	}

	// Check if token exists
	storedHash, err := s.Store.GetSetting(ctx, "outbox_feed_token")
	if err == nil && storedHash != "" {
		// Token exists but we only have the hash - we can't return the plaintext
		// This should only be called when user explicitly wants to see/regenerate
		return "", errors.New("token exists but plaintext not available; regenerate to get new token")
	}

	// Generate new token
	token, err := feed.GenerateFeedToken()
	if err != nil {
		return "", err
	}

	// Hash and store
	hash, err := feed.HashFeedToken(token)
	if err != nil {
		return "", err
	}

	if err := s.Store.SetSetting(ctx, "outbox_feed_token", hash); err != nil {
		return "", err
	}

	return token, nil
}

// RegenerateOutboxFeedToken generates a new feed token and stores its bcrypt hash
func (s *Service) RegenerateOutboxFeedToken(ctx context.Context) (string, error) {
	if s.Store == nil {
		return "", errors.New("core: store is not initialized")
	}

	// Generate new token
	token, err := feed.GenerateFeedToken()
	if err != nil {
		return "", err
	}

	// Hash and store
	hash, err := feed.HashFeedToken(token)
	if err != nil {
		return "", err
	}

	if err := s.Store.SetSetting(ctx, "outbox_feed_token", hash); err != nil {
		return "", err
	}

	return token, nil
}

// loadAutoExportSettings reads auto-export toggles from the store.
func (s *Service) loadAutoExportSettings(ctx context.Context) {
	if s.Store == nil {
		return
	}
	s.autoExportMu.Lock()
	defer s.autoExportMu.Unlock()

	obsVal, _ := s.Store.GetSetting(ctx, "obsidian_auto_export")
	s.autoExportObsidian = obsVal == "true"

	notionVal, _ := s.Store.GetSetting(ctx, "notion_auto_export")
	s.autoExportNotion = notionVal == "true"

	joplinVal, _ := s.Store.GetSetting(ctx, "joplin_auto_export")
	s.autoExportJoplin = joplinVal == "true"
}

// TriggerAutoExportOnStatusChange fires when card status enters doing/done states.
// Exported so web handlers can call it after a successful status update.
func (s *Service) TriggerAutoExportOnStatusChange(ctx context.Context, card port.Card, oldStatus, newStatus string) {
	doingStates := map[string]bool{
		port.StatusToDo:       true,
		port.StatusInProgress: true,
		port.StatusDone:       true,
	}
	if !doingStates[newStatus] || doingStates[oldStatus] {
		return // Only trigger on transition INTO doing/done
	}
	s.loadAutoExportSettings(ctx)
	s.autoExportCard(ctx, card.ID)
}

// TriggerAutoExportOnResearchComplete fires when research completes.
// Exported so core.executeResearch can call it after marking research done.
func (s *Service) TriggerAutoExportOnResearchComplete(ctx context.Context, cardID int64) {
	s.loadAutoExportSettings(ctx)
	s.autoExportCard(ctx, cardID)
}

// autoExportCard runs exports to all enabled sinks with 15s timeout.
func (s *Service) autoExportCard(ctx context.Context, cardID int64) {
	s.autoExportMu.RLock()
	obsidian := s.autoExportObsidian
	notion := s.autoExportNotion
	joplin := s.autoExportJoplin
	s.autoExportMu.RUnlock()

	if !obsidian && !notion && !joplin {
		return
	}

	// Run detached with 15s timeout
	exportCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)

	s.WG.Add(1)
	go func() {
		defer s.WG.Done()
		defer cancel()

		if obsidian {
			if err := s.ExportCardToSink(exportCtx, port.SinkObsidian, cardID); err != nil {
				s.Logf("auto-export obsidian card %d: %v", cardID, err)
			}
		}
		if notion {
			if err := s.ExportCardToSink(exportCtx, port.SinkNotion, cardID); err != nil {
				s.Logf("auto-export notion card %d: %v", cardID, err)
			}
		}
		if joplin {
			if err := s.ExportCardToSink(exportCtx, port.SinkJoplin, cardID); err != nil {
				s.Logf("auto-export joplin card %d: %v", cardID, err)
			}
		}
	}()
}

// CaptureLookupResult describes whether a URL has already been captured.
type CaptureLookupResult struct {
	Found      bool      `json:"found"`
	CaptureID  int64     `json:"capture_id,omitempty"`
	CardID     int64     `json:"card_id,omitempty"`
	Title      string    `json:"title,omitempty"`
	HasArticle bool      `json:"has_article"`
	CreatedAt  time.Time `json:"created_at,omitempty"`
}

// LookupCaptureByURL checks if rawURL (after canonicalization) already exists.
func (s *Service) LookupCaptureByURL(ctx context.Context, rawURL string) (CaptureLookupResult, error) {
	if s.Store == nil {
		return CaptureLookupResult{}, nil
	}
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return CaptureLookupResult{}, nil
	}
	capRec, err := s.Store.GetCaptureByNormalizedURL(ctx, rawURL)
	if err != nil {
		if !errors.Is(err, port.ErrNotFound) {
			return CaptureLookupResult{}, err
		}
		// Legacy data: a card saved before captures existed.
		card, lerr := s.findLegacyCardByURL(ctx, rawURL)
		if lerr != nil {
			if errors.Is(lerr, port.ErrNotFound) {
				return CaptureLookupResult{Found: false}, nil
			}
			return CaptureLookupResult{}, lerr
		}
		return CaptureLookupResult{
			Found:      true,
			CaptureID:  0,
			CardID:     card.ID,
			Title:      card.Title,
			HasArticle: false,
			CreatedAt:  card.CreatedAt,
		}, nil
	}
	res := CaptureLookupResult{
		Found:      true,
		CaptureID:  capRec.ID,
		Title:      capRec.Title,
		HasArticle: strings.TrimSpace(capRec.ArticleHTML) != "",
		CreatedAt:  capRec.CreatedAt,
	}
	card, cerr := s.linkedCardForCapture(ctx, capRec)
	if cerr == nil {
		res.CardID = card.ID
		if res.Title == "" {
			res.Title = card.Title
		}
	} else if !errors.Is(cerr, port.ErrNotFound) {
		return CaptureLookupResult{}, cerr
	}
	return res, nil
}

// UpdateCaptureResult is returned by UpdateCaptureArticle.
type UpdateCaptureResult struct {
	CaptureID        int64
	CardID           int64
	ArticleTruncated bool
}

// UpdateCaptureArticle overwrites the stored article_html and plain text of an
// existing capture matched by normalized URL while strictly preserving the
// linked card's user notes, comments, status, horizon, and existing tags.
// When reanalyze is requested (or omitted and the previous capture lacked an
// article snapshot), it runs non-destructive ReanalyzeCard in place.
func (s *Service) UpdateCaptureArticle(ctx context.Context, share capture.Share) (UpdateCaptureResult, error) {
	if s.Store == nil {
		return UpdateCaptureResult{}, errors.New("core: no store configured")
	}
	sourceURL := strings.TrimSpace(share.URL)
	if sourceURL == "" {
		return UpdateCaptureResult{}, port.ErrNotFound
	}
	capRec, err := s.Store.GetCaptureByNormalizedURL(ctx, sourceURL)
	if err != nil {
		if !errors.Is(err, port.ErrNotFound) {
			return UpdateCaptureResult{}, err
		}
		return s.updateLegacyCardArticle(ctx, share, sourceURL)
	}

	hadArticle := strings.TrimSpace(capRec.ArticleHTML) != ""
	cleanHTML, truncated := sanitizehtml.SanitizeAndTruncate(share.ArticleHTML, sanitizehtml.DefaultMaxBytes)
	isTruncated := truncated || share.ArticleTruncated
	plain := sanitizehtml.PlainText(cleanHTML)

	if cleanHTML != "" {
		capRec.ArticleHTML = cleanHTML
		capRec.ArticleTruncated = isTruncated
	}
	if plain != "" {
		capRec.Text = clipRunes(plain, 50000)
	}
	if strings.TrimSpace(capRec.Title) == "" && strings.TrimSpace(share.Title) != "" {
		capRec.Title = clipRunes(strings.TrimSpace(share.Title), 1000)
	}
	if capRec.NormalizedURL == "" {
		capRec.NormalizedURL = urlnorm.Normalize(capRec.SourceURL)
	}
	newCover := urlnorm.NormalizeCoverImageURL(share.CoverImage, sourceURL)
	if newCover != "" {
		capRec.CoverImage = newCover
	}

	updatedCap, err := s.Store.UpdateCapture(ctx, capRec)
	if err != nil {
		return UpdateCaptureResult{}, err
	}

	var cardID int64
	if card, cerr := s.linkedCardForCapture(ctx, updatedCap); cerr == nil {
		cardID = card.ID
		// Only fill cover image when the card currently has none; never overwrite
		// an existing or manually edited cover.
		if newCover != "" && strings.TrimSpace(card.CoverImage) == "" {
			if _, uerr := s.Store.UpdateCard(ctx, cardID, port.CardPatch{CoverImage: &newCover}); uerr != nil {
				s.Logf("core: set cover image on update %d: %v", cardID, uerr)
			}
		}
	} else if !errors.Is(cerr, port.ErrNotFound) {
		return UpdateCaptureResult{}, cerr
	}

	// Append a newly typed note to the existing card note; never replace it.
	if note := strings.TrimSpace(share.Caption); note != "" && cardID > 0 {
		if card, gerr := s.Store.GetCard(ctx, cardID); gerr == nil && !noteAlreadyPresent(card.SourceNote, note) {
			merged := note
			if existing := strings.TrimSpace(card.SourceNote); existing != "" {
				merged = existing + "\n\n" + note
			}
			if _, uerr := s.Store.UpdateCard(ctx, cardID, port.CardPatch{Note: &merged}); uerr != nil {
				s.Logf("core: append note on update %d: %v", cardID, uerr)
			}
		}
	}

	shouldReanalyze := !hadArticle
	if share.Reanalyze != nil {
		shouldReanalyze = *share.Reanalyze
	}
	if shouldReanalyze && cardID > 0 {
		if _, rerr := s.ReanalyzeCard(ctx, cardID); rerr != nil {
			s.Logf("core: reanalyze updated capture card %d: %v", cardID, rerr)
		}
	}

	return UpdateCaptureResult{
		CaptureID:        updatedCap.ID,
		CardID:           cardID,
		ArticleTruncated: updatedCap.ArticleTruncated,
	}, nil
}

// updateLegacyCardArticle handles "overwrite article" for a legacy card that has
// no capture row: it creates a capture holding the article, links the legacy card
// to it, and keeps the card's notes, comments, status, horizon, and tags.
func (s *Service) updateLegacyCardArticle(ctx context.Context, share capture.Share, sourceURL string) (UpdateCaptureResult, error) {
	legacyCard, err := s.findLegacyCardByURL(ctx, sourceURL)
	if err != nil {
		return UpdateCaptureResult{}, err
	}

	cleanHTML, truncated := sanitizehtml.SanitizeAndTruncate(share.ArticleHTML, sanitizehtml.DefaultMaxBytes)
	isTruncated := truncated || share.ArticleTruncated
	plain := sanitizehtml.PlainText(cleanHTML)

	title := strings.TrimSpace(share.Title)
	if title == "" {
		title = legacyCard.Title
	}
	newCover := urlnorm.NormalizeCoverImageURL(share.CoverImage, sourceURL)
	newCap, err := s.Store.CreateCapture(ctx, port.Capture{
		Kind:             capture.KindLink,
		SourceURL:        sourceURL,
		NormalizedURL:    urlnorm.Normalize(sourceURL),
		SourceChannel:    share.SourceChannel,
		Title:            clipRunes(title, 1000),
		Text:             clipRunes(plain, 50000),
		Caption:          clipRunes(strings.TrimSpace(share.Caption), 5000),
		CoverImage:       newCover,
		ArticleHTML:      cleanHTML,
		ArticleTruncated: isTruncated,
	})
	if err != nil {
		return UpdateCaptureResult{}, err
	}

	linkPatch := port.CardPatch{CaptureID: &newCap.ID}
	if newCover != "" && strings.TrimSpace(legacyCard.CoverImage) == "" {
		linkPatch.CoverImage = &newCover
	}
	if _, lerr := s.Store.UpdateCard(ctx, legacyCard.ID, linkPatch); lerr != nil {
		return UpdateCaptureResult{}, lerr
	}

	if note := strings.TrimSpace(share.Caption); note != "" {
		if card, gerr := s.Store.GetCard(ctx, legacyCard.ID); gerr == nil && !noteAlreadyPresent(card.SourceNote, note) {
			merged := note
			if existing := strings.TrimSpace(card.SourceNote); existing != "" {
				merged = existing + "\n\n" + note
			}
			if _, uerr := s.Store.UpdateCard(ctx, legacyCard.ID, port.CardPatch{Note: &merged}); uerr != nil {
				s.Logf("core: append note on legacy update %d: %v", legacyCard.ID, uerr)
			}
		}
	}

	shouldReanalyze := true // the legacy card had no stored article snapshot
	if share.Reanalyze != nil {
		shouldReanalyze = *share.Reanalyze
	}
	if shouldReanalyze {
		if _, rerr := s.ReanalyzeCard(ctx, legacyCard.ID); rerr != nil {
			s.Logf("core: reanalyze legacy card %d: %v", legacyCard.ID, rerr)
		}
	}

	return UpdateCaptureResult{
		CaptureID:        newCap.ID,
		CardID:           legacyCard.ID,
		ArticleTruncated: newCap.ArticleTruncated,
	}, nil
}

// noteAlreadyPresent reports whether note already appears as a paragraph of existing.
func noteAlreadyPresent(existing, note string) bool {
	existing = strings.TrimSpace(existing)
	if existing == "" {
		return false
	}
	if existing == note {
		return true
	}
	for _, part := range strings.Split(existing, "\n\n") {
		if strings.TrimSpace(part) == note {
			return true
		}
	}
	return false
}
