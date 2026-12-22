package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"sparkkeep/internal/analyze"
	"sparkkeep/internal/asr"
	"sparkkeep/internal/capture"
	"sparkkeep/internal/channel"
	"sparkkeep/internal/config"
	"sparkkeep/internal/port"
	"sparkkeep/internal/research"
	"sparkkeep/internal/store"
	"sparkkeep/internal/webhook"
)

// --- stubs -----------------------------------------------------------------

// stubStore is an in-memory port.Store.
type stubStore struct {
	cards       map[int64]port.Card
	captures    map[int64]port.Capture
	researches  map[int64]port.Research
	settings    map[string]string
	channelMsgs map[string]int64
	nextCard    int64
	nextCap     int64
	nextRes     int64
}

func newStubStore() *stubStore {
	return &stubStore{
		cards:       map[int64]port.Card{},
		captures:    map[int64]port.Capture{},
		researches:  map[int64]port.Research{},
		settings:    map[string]string{},
		channelMsgs: map[string]int64{},
	}
}

func (s *stubStore) Ping(_ context.Context) error { return nil }

func (s *stubStore) CreateCard(_ context.Context, c port.Card) (port.Card, error) {
	s.nextCard++
	c.ID = s.nextCard
	if c.References == nil {
		c.References = []port.Reference{}
	}
	c.CreatedAt = time.Now().UTC()
	c.UpdatedAt = c.CreatedAt
	s.cards[c.ID] = c
	return c, nil
}

func (s *stubStore) GetCard(_ context.Context, id int64) (port.Card, error) {
	c, ok := s.cards[id]
	if !ok {
		return port.Card{}, port.ErrNotFound
	}
	return c, nil
}

func (s *stubStore) GetCardBySourceURL(_ context.Context, url string) (port.Card, error) {
	url = strings.TrimSpace(url)
	if url == "" {
		return port.Card{}, port.ErrNotFound
	}
	for _, c := range s.cards {
		if c.SourceURL == url {
			return c, nil
		}
	}
	return port.Card{}, port.ErrNotFound
}

func (s *stubStore) ListCards(context.Context, port.CardFilter) ([]port.Card, error) {
	return nil, nil
}

func (s *stubStore) UpdateCard(_ context.Context, id int64, p port.CardPatch) (port.Card, error) {
	c, ok := s.cards[id]
	if !ok {
		return port.Card{}, port.ErrNotFound
	}
	if p.Title != nil {
		c.Title = *p.Title
	}
	if p.Summary != nil {
		c.Summary = *p.Summary
	}
	if p.Status != nil {
		c.Status = *p.Status
	}
	if p.Horizon != nil {
		c.Horizon = *p.Horizon
	}
	if p.Note != nil {
		c.SourceNote = *p.Note
	}
	if p.SourceURL != nil {
		c.SourceURL = *p.SourceURL
	}
	if p.CaptureID != nil {
		c.CaptureID = p.CaptureID
	}
	if p.References != nil {
		c.References = *p.References
	}
	if p.ProposedActions != nil {
		c.ProposedActions = *p.ProposedActions
		if p.ActionsSource == nil {
			c.ActionsSource = "user"
		}
	}
	if p.ActionsSource != nil {
		c.ActionsSource = *p.ActionsSource
	}
	if p.ResearchVerdict != nil {
		c.ResearchVerdict = *p.ResearchVerdict
	}
	if p.ResearchConfidence != nil {
		c.ResearchConfidence = *p.ResearchConfidence
	}
	if p.SuggestedHorizon != nil {
		c.SuggestedHorizon = *p.SuggestedHorizon
	}
	if p.SuggestedTags != nil {
		c.SuggestedTags = *p.SuggestedTags
	}
	if p.TLDR != nil {
		c.TLDR = *p.TLDR
		if p.ExecutiveSummary == nil {
			c.ExecutiveSummary = *p.TLDR
		}
	}
	if p.WhyCare != nil {
		c.WhyCare = *p.WhyCare
		if p.ValueProposition == nil {
			c.ValueProposition = *p.WhyCare
		}
	}
	if p.ExecutiveSummary != nil {
		c.ExecutiveSummary = *p.ExecutiveSummary
	}
	if p.ValueProposition != nil {
		c.ValueProposition = *p.ValueProposition
	}
	if p.Claims != nil {
		c.Claims = *p.Claims
	}
	if p.OpenQuestions != nil {
		c.OpenQuestions = *p.OpenQuestions
	}
	if p.Signals != nil {
		c.Signals = *p.Signals
	}
	if p.Worthiness != nil {
		c.Worthiness = *p.Worthiness
	}
	if p.AnalysisFailed != nil {
		c.AnalysisFailed = *p.AnalysisFailed
	}
	if p.ResearchState != nil {
		c.ResearchState = *p.ResearchState
	}
	c.UpdatedAt = time.Now().UTC()
	s.cards[id] = c
	return c, nil
}

func (s *stubStore) DeleteCard(_ context.Context, id int64) error {
	if _, ok := s.cards[id]; !ok {
		return port.ErrNotFound
	}
	delete(s.cards, id)
	return nil
}

func (s *stubStore) CreateCapture(_ context.Context, c port.Capture) (port.Capture, error) {
	if c.SourceURL != "" {
		for _, existing := range s.captures {
			if existing.SourceURL == c.SourceURL {
				return port.Capture{}, fmt.Errorf("%w: UNIQUE constraint failed: idx_captures_source", port.ErrConflict)
			}
		}
	}
	s.nextCap++
	c.ID = s.nextCap
	c.CreatedAt = time.Now().UTC()
	s.captures[c.ID] = c
	return c, nil
}

func (s *stubStore) GetCapture(_ context.Context, id int64) (port.Capture, error) {
	c, ok := s.captures[id]
	if !ok {
		return port.Capture{}, port.ErrNotFound
	}
	return c, nil
}

func (s *stubStore) GetCaptureBySourceURL(_ context.Context, url string) (port.Capture, error) {
	url = strings.TrimSpace(url)
	if url == "" {
		return port.Capture{}, port.ErrNotFound
	}
	for _, c := range s.captures {
		if c.SourceURL == url {
			return c, nil
		}
	}
	return port.Capture{}, port.ErrNotFound
}

func (s *stubStore) GetCaptureByNormalizedURL(_ context.Context, rawURL string) (port.Capture, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return port.Capture{}, port.ErrNotFound
	}
	for _, c := range s.captures {
		if c.NormalizedURL == rawURL || c.SourceURL == rawURL {
			return c, nil
		}
	}
	return port.Capture{}, port.ErrNotFound
}

func (s *stubStore) GetCardByCaptureID(_ context.Context, captureID int64) (port.Card, error) {
	for _, c := range s.cards {
		if c.CaptureID != nil && *c.CaptureID == captureID {
			return c, nil
		}
	}
	return port.Card{}, port.ErrNotFound
}

func (s *stubStore) UpdateCapture(_ context.Context, c port.Capture) (port.Capture, error) {
	if _, ok := s.captures[c.ID]; !ok {
		return port.Capture{}, port.ErrNotFound
	}
	s.captures[c.ID] = c
	return c, nil
}

func (s *stubStore) SetCardTags(_ context.Context, id int64, tags []string) error {
	c, ok := s.cards[id]
	if !ok {
		return port.ErrNotFound
	}
	c.Tags = tags
	s.cards[id] = c
	return nil
}

func (s *stubStore) SetCardReferences(_ context.Context, id int64, refs []port.Reference) error {
	c, ok := s.cards[id]
	if !ok {
		return port.ErrNotFound
	}
	c.References = refs
	s.cards[id] = c
	return nil
}

func (s *stubStore) ListTags(context.Context) ([]port.Tag, error) {
	return nil, nil
}

func (s *stubStore) CreateResearch(_ context.Context, cardID int64, query string, playbookID ...*int64) (port.Research, error) {
	s.nextRes++
	var pid *int64
	if len(playbookID) > 0 {
		pid = playbookID[0]
	}
	r := port.Research{ID: s.nextRes, CardID: cardID, Status: "queued", Query: query, PlaybookID: pid, CreatedAt: time.Now().UTC()}
	s.researches[r.ID] = r
	return r, nil
}

func (s *stubStore) CreatePlaybook(_ context.Context, pb port.Playbook) (port.Playbook, error) {
	return pb, nil
}
func (s *stubStore) GetPlaybook(_ context.Context, id int64) (port.Playbook, error) {
	return port.Playbook{ID: id, Name: "Default", IsBuiltin: true}, nil
}
func (s *stubStore) ListPlaybooks(_ context.Context) ([]port.Playbook, error) {
	return []port.Playbook{{ID: 1, Name: "Default", IsBuiltin: true}}, nil
}
func (s *stubStore) UpdatePlaybook(_ context.Context, pb port.Playbook) (port.Playbook, error) {
	return pb, nil
}
func (s *stubStore) DeletePlaybook(_ context.Context, id int64) error {
	return nil
}
func (s *stubStore) DuplicatePlaybook(_ context.Context, id int64) (port.Playbook, error) {
	return port.Playbook{ID: 2, Name: "Copy"}, nil
}
func (s *stubStore) GetDefaultPlaybook(_ context.Context) (port.Playbook, error) {
	return port.Playbook{ID: 1, Name: "Default", IsBuiltin: true}, nil
}
func (s *stubStore) ResolvePlaybook(_ context.Context, cardID int64, explicitPlaybookID ...*int64) (port.Playbook, error) {
	if len(explicitPlaybookID) > 0 && explicitPlaybookID[0] != nil {
		return s.GetPlaybook(context.Background(), *explicitPlaybookID[0])
	}
	return s.GetDefaultPlaybook(context.Background())
}

func (s *stubStore) HasActiveResearch(_ context.Context, cardID int64) (bool, error) {
	for _, r := range s.researches {
		if r.CardID == cardID && (r.Status == "queued" || r.Status == "running") {
			return true, nil
		}
	}
	return false, nil
}

func (s *stubStore) SetResearchFeedback(_ context.Context, id int64, rating, comment string) error {
	r, ok := s.researches[id]
	if !ok {
		return port.ErrNotFound
	}
	r.FeedbackRating = &rating
	r.FeedbackComment = &comment
	s.researches[id] = r
	return nil
}

func (s *stubStore) GetPipelineMetrics(_ context.Context) (port.PipelineMetrics, error) {
	return port.PipelineMetrics{
		RunsByPlaybook: make(map[string]int),
		TriageByStatus: make(map[string]int),
	}, nil
}

func (s *stubStore) SetResearch(_ context.Context, id int64, status, findings, errMsg string) (port.Research, error) {
	r, ok := s.researches[id]
	if !ok {
		return port.Research{}, port.ErrNotFound
	}
	r.Status, r.Findings, r.Error = status, findings, errMsg
	s.researches[id] = r
	return r, nil
}

func (s *stubStore) UpdateResearchProgress(_ context.Context, id int64, status, query string, steps []port.ResearchStep, sources []port.Source, plan *port.ResearchPlan, result *port.ResearchResult, tokens int) error {
	r, ok := s.researches[id]
	if !ok {
		return port.ErrNotFound
	}
	r.Status = status
	if query != "" {
		r.Query = query
	}
	r.Steps = steps
	r.Sources = sources
	r.Plan = plan
	r.Result = result
	r.Tokens = tokens
	s.researches[id] = r
	return nil
}

func (s *stubStore) GetResearch(_ context.Context, id int64) (port.Research, error) {
	r, ok := s.researches[id]
	if !ok {
		return port.Research{}, port.ErrNotFound
	}
	return r, nil
}

func (s *stubStore) ListResearch(context.Context) ([]port.Research, error) {
	return nil, nil
}

func (s *stubStore) ListResearchByCard(_ context.Context, cardID int64) ([]port.Research, error) {
	var out []port.Research
	for _, r := range s.researches {
		if r.CardID == cardID {
			out = append(out, r)
		}
	}
	return out, nil
}

func (s *stubStore) GetResearchFindings(_ context.Context, id int64) (string, error) {
	r, ok := s.researches[id]
	if !ok {
		return "", port.ErrNotFound
	}
	return r.Findings, nil
}

func (s *stubStore) ShelveStale(_ context.Context, _ int) (int64, error) {
	var count int64
	for id, c := range s.cards {
		if c.Status != port.StatusDone && c.Status != port.StatusDismissed && c.Status != "shelved" {
			c.Status = "shelved"
			s.cards[id] = c
			count++
		}
	}
	return count, nil
}

func (s *stubStore) GetSetting(_ context.Context, key string) (string, error) {
	if s.settings != nil {
		if v, ok := s.settings[key]; ok {
			return v, nil
		}
	}
	return "", port.ErrNotFound
}

func (s *stubStore) SetSetting(_ context.Context, key, val string) error {
	if s.settings == nil {
		s.settings = map[string]string{}
	}
	s.settings[key] = val
	return nil
}

func (s *stubStore) ListSettings(context.Context) (map[string]string, error) {
	if s.settings == nil {
		return map[string]string{}, nil
	}
	out := make(map[string]string, len(s.settings))
	for k, v := range s.settings {
		out[k] = v
	}
	return out, nil
}

func (s *stubStore) GetCardTypes(_ context.Context) ([]string, error) {
	if s.settings != nil {
		if val, ok := s.settings["card_types"]; ok && strings.TrimSpace(val) != "" {
			var types []string
			if err := json.Unmarshal([]byte(val), &types); err == nil && types != nil {
				return types, nil
			}
		}
	}
	res := make([]string, len(port.DefaultCardTypes))
	copy(res, port.DefaultCardTypes)
	return res, nil
}

func (s *stubStore) SetCardTypes(_ context.Context, types []string) error {
	if s.settings == nil {
		s.settings = map[string]string{}
	}
	if types == nil {
		types = []string{}
	}
	data, err := json.Marshal(types)
	if err != nil {
		return err
	}
	s.settings["card_types"] = string(data)
	return nil
}

func (s *stubStore) RecoverInterruptedResearch(_ context.Context) (int, error) {
	n := 0
	for id, r := range s.researches {
		if r.Status == "running" {
			r.Status = "failed"
			r.Error = "interrupted by server restart"
			s.researches[id] = r
			n++
		}
	}
	return n, nil
}

func (s *stubStore) GetNextQueuedResearch(_ context.Context, asOf time.Time) (*port.Research, error) {
	var best *port.Research
	for _, r := range s.researches {
		if r.Status != "queued" {
			continue
		}
		if r.ScheduledFor != nil && r.ScheduledFor.After(asOf) {
			continue
		}
		if best == nil || r.ID < best.ID {
			curr := r
			best = &curr
		}
	}
	return best, nil
}

func (s *stubStore) CountQueuedAhead(_ context.Context, researchID int64) (int, error) {
	target, ok := s.researches[researchID]
	if !ok {
		return 0, nil
	}
	n := 0
	for _, r := range s.researches {
		if r.Status == "queued" && r.ID < target.ID {
			n++
		}
	}
	return n, nil
}

func (s *stubStore) BatchQueueResearch(ctx context.Context, cardIDs []int64, playbookID *int64, scheduledFor *time.Time, batchID string) ([]port.Research, error) {
	var queued []port.Research
	for _, cid := range cardIDs {
		active, _ := s.HasActiveResearch(ctx, cid)
		if active {
			continue
		}
		r, err := s.CreateResearch(ctx, cid, "", playbookID)
		if err != nil {
			return nil, err
		}
		r.ScheduledFor = scheduledFor
		if batchID != "" {
			r.BatchID = &batchID
		}
		s.researches[r.ID] = r
		queued = append(queued, r)
	}
	return queued, nil
}

func (s *stubStore) FindCardsForRule(ctx context.Context, filter port.ResearchRuleFilter, maxCards int, asOf time.Time) ([]port.Card, error) {
	if maxCards <= 0 {
		maxCards = 10
	}
	var res []port.Card
	for _, c := range s.cards {
		if len(res) >= maxCards {
			break
		}
		active, _ := s.HasActiveResearch(ctx, c.ID)
		if active {
			continue
		}
		if filter.Status != "" && !strings.EqualFold(c.Status, filter.Status) {
			continue
		}
		if filter.Worthiness != "" && !strings.EqualFold(c.Worthiness.Level, filter.Worthiness) {
			continue
		}
		if filter.Type != "" && !strings.EqualFold(c.Type, filter.Type) {
			continue
		}
		res = append(res, c)
	}
	return res, nil
}

func (s *stubStore) ListCompletedResearchSince(_ context.Context, since time.Time) ([]port.Research, error) {
	var res []port.Research
	for _, r := range s.researches {
		if r.Status == "done" || r.Status == "failed" {
			if r.CreatedAt.After(since) || r.CreatedAt.Equal(since) {
				res = append(res, r)
			}
		}
	}
	return res, nil
}

func (s *stubStore) AddCardComment(_ context.Context, cardID int64, content string) (port.CardComment, error) {
	return port.CardComment{ID: 1, CardID: cardID, Content: content, CreatedAt: time.Now().UTC()}, nil
}

func (s *stubStore) ListCardComments(_ context.Context, cardID int64) ([]port.CardComment, error) {
	return nil, nil
}

func (s *stubStore) RecordChannelMessage(_ context.Context, channel, msgID string, cardID int64) error {
	if s.channelMsgs == nil {
		s.channelMsgs = make(map[string]int64)
	}
	s.channelMsgs[channel+":"+msgID] = cardID
	return nil
}

func (s *stubStore) GetCardIDByChannelMessage(_ context.Context, channel, msgID string) (int64, error) {
	if s.channelMsgs != nil {
		if id, ok := s.channelMsgs[channel+":"+msgID]; ok {
			return id, nil
		}
	}
	return 0, port.ErrNotFound
}

func (s *stubStore) Close() error { return nil }

// stubChannel records notifications; when err is set Notify returns it.
type stubChannel struct {
	mu       sync.Mutex
	notifies []port.Notification
	err      error
}

func (c *stubChannel) Notify(_ context.Context, n port.Notification) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.notifies = append(c.notifies, n)
	return c.err
}

// stubFetcher is a scriptable capture.Fetcher.
type stubFetcher struct {
	recognize    func(raw string) capture.Share
	fetch        func(s capture.Share) capture.Fetched
	fetchWithCtx func(ctx context.Context, s capture.Share) capture.Fetched
	mediaMeta    func(s capture.Share) capture.Fetched
	subtitles    func(s capture.Share) string
}

func (f stubFetcher) Recognize(raw string) capture.Share {
	if f.recognize == nil {
		return capture.Share{Kind: capture.KindText, Caption: raw}
	}
	return f.recognize(raw)
}
func (f stubFetcher) Fetch(s capture.Share) capture.Fetched {
	if f.fetch == nil {
		return capture.Fetched{Kind: s.Kind, URL: s.URL, Caption: s.Caption}
	}
	return f.fetch(s)
}
func (f stubFetcher) FetchWithContext(ctx context.Context, s capture.Share) capture.Fetched {
	if f.fetchWithCtx != nil {
		return f.fetchWithCtx(ctx, s)
	}
	return f.Fetch(s)
}
func (f stubFetcher) MediaMeta(s capture.Share) capture.Fetched {
	if f.mediaMeta == nil {
		return capture.Fetched{Kind: s.Kind, URL: s.URL, Caption: s.Caption}
	}
	return f.mediaMeta(s)
}
func (f stubFetcher) Subtitles(s capture.Share) string {
	if f.subtitles == nil {
		return ""
	}
	return f.subtitles(s)
}

// textFetcher recognizes via the real capturer and returns caption-as-text
// fetches (no HTTP anywhere).
func textFetcher() capture.Fetcher {
	return stubFetcher{
		recognize: capture.Recognize,
		fetch: func(s capture.Share) capture.Fetched {
			return capture.Fetched{Kind: s.Kind, URL: s.URL, Caption: s.Caption, Text: s.Caption}
		},
		mediaMeta: func(s capture.Share) capture.Fetched {
			return capture.Fetched{Kind: s.Kind, URL: s.URL, Caption: s.Caption, Text: s.Caption}
		},
	}
}

// llmStub answers /chat/completions with a canned content (200) or a bare
// status, for the strict-JSON Analyze path.
func llmStub(status int, content string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		fmt.Fprintf(w, `{"choices":[{"message":{"content":%s}}]}`, strconv.Quote(content))
	}))
}

// researchLLM answers Ask calls: query-build gets a one-line query, the
// synthesis prompt is echoed back so the report carries "## Findings".
func researchLLM() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(body, &req)
		last := ""
		if n := len(req.Messages); n > 0 {
			last = req.Messages[n-1].Content
		}
		content := last
		if strings.Contains(last, "web search query") {
			content = "cli-fi reading list"
		}
		fmt.Fprintf(w, `{"choices":[{"message":{"content":%s}}]}`, strconv.Quote(content))
	}))
}

// analyzeClient returns a real client pointed at the stub server.
func analyzeClient(llm *httptest.Server) *analyze.Client {
	if llm == nil {
		return nil
	}
	return analyze.New(config.Config{LLMBase: llm.URL, LLMModel: "stub"}, llm.Client())
}

// baseSvc returns a Service wired to the stubs; tests override Fetcher and
// Runner as needed.
func baseSvc(t *testing.T, st port.Store, ch *stubChannel, llm *httptest.Server) *Service {
	t.Helper()
	ac := analyzeClient(llm)
	return &Service{
		Store:   st,
		Channel: ch,
		Fetcher: capture.Capture{},
		Analyze: ac,
		Vision:  ac,
		ASR:     asr.New(config.Config{}),
		Runner:  research.New(config.Config{}, ac),
		Logf:    t.Logf,
	}
}

// promptSpy records the last curator prompt it was sent and answers with a
// one-card analysis.
type promptSpy struct {
	mu     sync.Mutex
	prompt string
}

func (p *promptSpy) server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		for _, m := range body.Messages {
			if m.Role != "user" {
				continue
			}
			var text string
			if json.Unmarshal(m.Content, &text) == nil {
				p.mu.Lock()
				p.prompt = text
				p.mu.Unlock()
			}
		}
		io.WriteString(w, `{"choices":[{"message":{"content":`+
			`"{\"executive_summary\":\"s\",\"value_proposition\":\"v\",`+
			`\"proposed_actions\":[\"a\"],\"cards\":[{\"title\":\"t\",`+
			`\"summary\":\"s\",\"horizon\":\"short-term\",\"tags\":[],\"links\":[]}]}"`+
			`}}]}`)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (p *promptSpy) last() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.prompt
}

// fakeVision returns a canned image digest.
type fakeVision struct{ digest string }

func (f *fakeVision) Describe(ctx context.Context, img capture.File, hint string) (string, error) {
	return f.digest, nil
}

type fakeVisionMulti struct {
	digests map[string]string
}

func (f *fakeVisionMulti) Describe(ctx context.Context, img capture.File, hint string) (string, error) {
	if f.digests != nil {
		if d, ok := f.digests[img.Name]; ok {
			return d, nil
		}
	}
	return "diagram: " + img.Name, nil
}

// fakeASR returns a canned transcript.
type fakeASR struct{ text string }

func (f *fakeASR) Transcribe(ctx context.Context, ffile capture.File) (string, error) {
	return f.text, nil
}

// --- Capture ----------------------------------------------------------------

func TestCaptureTextSingleIdea(t *testing.T) {
	llm := llmStub(http.StatusOK, `[{"title":"Do X","summary":"do it soon","horizon":"lifetime","tags":["go","x"],"links":[]}]`)
	defer llm.Close()
	st := newStubStore()
	ch := &stubChannel{}
	s := baseSvc(t, st, ch, llm)
	s.Fetcher = textFetcher()

	ids, err := s.Capture(context.Background(), "a cool idea")
	if err != nil {
		t.Fatalf("Capture err: %v", err)
	}
	if len(ids) != 1 {
		t.Fatalf("ids = %v, want one card", ids)
	}
	c, err := st.GetCard(context.Background(), ids[0])
	if err != nil {
		t.Fatalf("GetCard: %v", err)
	}
	if c.Title != "Do X" || c.Horizon != port.HorizonLongTerm {
		t.Fatalf("card = %+v", c)
	}
	if len(c.Tags) != 2 || c.Tags[0] != "go" || c.Tags[1] != "x" {
		t.Fatalf("tags = %v", c.Tags)
	}
	if len(ch.notifies) != 1 || ch.notifies[0].Kind != "created" || ch.notifies[0].Card.ID != ids[0] {
		t.Fatalf("notifies = %+v", ch.notifies)
	}
}

func TestCaptureBriefing(t *testing.T) {
	briefingJSON := `{
		"executive_summary": "Action Engine V2 transforms bookmarks into actions.",
		"value_proposition": "Automated briefings and next steps.",
		"proposed_actions": ["Review queue", "Archive old notes"],
		"cards": [
			{"title":"Action Engine","summary":"V2 engine","horizon":"short-term","tags":["v2"],"links":[]}
		]
	}`
	llm := llmStub(http.StatusOK, briefingJSON)
	defer llm.Close()
	st := newStubStore()
	ch := &stubChannel{}
	s := baseSvc(t, st, ch, llm)
	s.Fetcher = textFetcher()

	ids, err := s.Capture(context.Background(), "https://sparkkeep.local")
	if err != nil {
		t.Fatalf("Capture err: %v", err)
	}
	if len(ids) != 1 {
		t.Fatalf("ids = %v, want 1", ids)
	}
	c, err := st.GetCard(context.Background(), ids[0])
	if err != nil {
		t.Fatalf("GetCard: %v", err)
	}
	if c.ExecutiveSummary != "Action Engine V2 transforms bookmarks into actions." {
		t.Errorf("c.ExecutiveSummary = %q", c.ExecutiveSummary)
	}
	if c.ValueProposition != "Automated briefings and next steps." {
		t.Errorf("c.ValueProposition = %q", c.ValueProposition)
	}
	if len(c.ProposedActions) != 2 || c.ProposedActions[0] != "Review queue" {
		t.Errorf("c.ProposedActions = %+v", c.ProposedActions)
	}
	if len(ch.notifies) != 1 || ch.notifies[0].Card.ExecutiveSummary != c.ExecutiveSummary {
		t.Errorf("notified card missing briefing: %+v", ch.notifies)
	}
}

func TestCaptureMultiIdeaSplits(t *testing.T) {
	llm := llmStub(http.StatusOK, `[{"title":"A","summary":"a","horizon":"short-term","tags":[],"links":[]},{"title":"B","summary":"b","horizon":"short-term","tags":[],"links":[]},{"title":"C","summary":"c","horizon":"short-term","tags":[],"links":[]}]`)
	defer llm.Close()
	st := newStubStore()
	ch := &stubChannel{}
	s := baseSvc(t, st, ch, llm)
	s.Fetcher = textFetcher()

	ids, err := s.Capture(context.Background(), "three ideas")
	if err != nil {
		t.Fatalf("Capture err: %v", err)
	}
	if len(ids) != 3 {
		t.Fatalf("ids = %v, want three cards", ids)
	}
	if len(ch.notifies) != 3 {
		t.Fatalf("notifies = %d, want 3", len(ch.notifies))
	}
	for _, n := range ch.notifies {
		if n.Kind != "created" {
			t.Fatalf("notify kind = %q, want created", n.Kind)
		}
	}
}

func TestCaptureAnalysisFailDegrades(t *testing.T) {
	llm := llmStub(http.StatusInternalServerError, "")
	defer llm.Close()
	st := newStubStore()
	ch := &stubChannel{}
	s := baseSvc(t, st, ch, llm)
	s.Fetcher = textFetcher()

	ids, err := s.Capture(context.Background(), "unlucky post")
	if err != nil {
		t.Fatalf("Capture err = %v, want nil (pipeline must survive LLM failure)", err)
	}
	if len(ids) != 1 {
		t.Fatalf("ids = %v, want one degradation card", ids)
	}
	c, _ := st.GetCard(context.Background(), ids[0])
	if c.Title != "Analysis failed" {
		t.Fatalf("title = %q, want Analysis failed", c.Title)
	}
	if len(ch.notifies) != 1 || ch.notifies[0].Kind != "analysis_failed" {
		t.Fatalf("notifies = %+v", ch.notifies)
	}
}

// TestCaptureZeroIdeasDegrades pins the reachable behavior for an empty
// model answer: analyze (task 030) maps `[]` to ErrInvalidResponse, so the
// spec's "Analyze success with zero ideas" short-circuit in Capture is dead
// code with the shipped client. The observable outcome is the graceful
// degradation card, not a hard error.
func TestCaptureZeroIdeasDegrades(t *testing.T) {
	llm := llmStub(http.StatusOK, `[]`)
	defer llm.Close()
	st := newStubStore()
	ch := &stubChannel{}
	s := baseSvc(t, st, ch, llm)
	s.Fetcher = textFetcher()

	ids, err := s.Capture(context.Background(), "nothing to see")
	if err != nil {
		t.Fatalf("Capture err = %v, want nil", err)
	}
	if len(ids) != 1 {
		t.Fatalf("ids = %v, want degradation card", ids)
	}
}

func TestCaptureTextIsSourceNote(t *testing.T) {
	llm := llmStub(http.StatusOK, `[{"title":"T","summary":"s","horizon":"short-term","tags":[],"links":[]}]`)
	defer llm.Close()
	st := newStubStore()
	ch := &stubChannel{}
	s := baseSvc(t, st, ch, llm)
	s.Fetcher = textFetcher()

	raw := "some pasted caption, not a url"
	ids, err := s.Capture(context.Background(), raw)
	if err != nil {
		t.Fatalf("Capture err: %v", err)
	}
	c, _ := st.GetCard(context.Background(), ids[0])
	if c.SourceNote != raw {
		t.Fatalf("SourceNote = %q, want %q", c.SourceNote, raw)
	}
	if c.SourceURL != "" {
		t.Fatalf("SourceURL = %q, want empty", c.SourceURL)
	}
}

func TestCaptureNotifyErrorStillStores(t *testing.T) {
	llm := llmStub(http.StatusOK, `[{"title":"A","summary":"a","horizon":"short-term","tags":[],"links":[]},{"title":"B","summary":"b","horizon":"short-term","tags":[],"links":[]}]`)
	defer llm.Close()
	st := newStubStore()
	ch := &stubChannel{err: errors.New("transport exploded")}
	s := baseSvc(t, st, ch, llm)
	s.Fetcher = textFetcher()

	ids, err := s.Capture(context.Background(), "still persists")
	if err != nil {
		t.Fatalf("Capture err = %v, want nil despite notify errors", err)
	}
	if len(ids) != 2 {
		t.Fatalf("ids = %v, want two cards stored", ids)
	}
}

func TestCaptureMultiCardSplitStoresAllLinkedToCapture(t *testing.T) {
	llmJSON := `[
		{"title":"Tool 1","summary":"First tool","horizon":"short-term","tags":[],"links":[]},
		{"title":"Tool 2","summary":"Second tool","horizon":"medium-term","tags":[],"links":[]},
		{"title":"Tool 3","summary":"Third tool","horizon":"long-term","tags":[],"links":[]}
	]`
	llm := llmStub(http.StatusOK, llmJSON)
	defer llm.Close()
	st := newStubStore()
	ch := &stubChannel{}
	s := baseSvc(t, st, ch, llm)

	ctx := context.Background()
	url := "https://example.com/10-tools-post"
	ids, err := s.Capture(ctx, url)
	if err != nil {
		t.Fatalf("Capture err: %v", err)
	}
	if len(ids) != 3 {
		t.Fatalf("Capture returned %d ids, want 3", len(ids))
	}
	if len(st.cards) != 3 {
		t.Fatalf("stored cards = %d, want 3", len(st.cards))
	}
	if len(ch.notifies) != 3 {
		t.Fatalf("notifications = %d, want 3", len(ch.notifies))
	}
	for _, n := range ch.notifies {
		if n.Kind != "created" {
			t.Errorf("notification kind = %q, want 'created'", n.Kind)
		}
	}

	// Verify all cards have the same capture_id and source_url
	var firstCapID *int64
	for _, id := range ids {
		c := st.cards[id]
		if c.SourceURL != url {
			t.Errorf("card %d source_url = %q, want %q", id, c.SourceURL, url)
		}
		if c.CaptureID == nil {
			t.Errorf("card %d capture_id is nil, want non-nil", id)
		} else if firstCapID == nil {
			firstCapID = c.CaptureID
		} else if *c.CaptureID != *firstCapID {
			t.Errorf("card %d capture_id = %d, want %d", id, *c.CaptureID, *firstCapID)
		}
	}

	if len(st.captures) != 1 {
		t.Fatalf("captures count = %d, want 1", len(st.captures))
	}
	capRow := st.captures[*firstCapID]
	if capRow.SourceURL != url {
		t.Errorf("capture source_url = %q, want %q", capRow.SourceURL, url)
	}

	// Now re-capture the same URL → duplicate path once
	dupIDs, err := s.Capture(ctx, url)
	if err != nil {
		t.Fatalf("repeat Capture err: %v", err)
	}
	if len(dupIDs) != 0 {
		t.Fatalf("repeat Capture ids = %v, want 0", dupIDs)
	}
	if len(st.cards) != 3 {
		t.Fatalf("cards after repeat capture = %d, want 3 (no new cards)", len(st.cards))
	}
	if len(ch.notifies) != 4 {
		t.Fatalf("notifications after repeat = %d, want 4 (3 created + 1 duplicate)", len(ch.notifies))
	}
	lastNotify := ch.notifies[len(ch.notifies)-1]
	if lastNotify.Kind != "duplicate" {
		t.Errorf("last notification kind = %q, want 'duplicate'", lastNotify.Kind)
	}
}

func TestCaptureFailurePersistsCapture(t *testing.T) {
	fail := llmStub(http.StatusInternalServerError, "")
	defer fail.Close()
	st := newStubStore()
	ch := &stubChannel{}
	s := baseSvc(t, st, ch, fail)

	url := "https://example.com/fail-post"
	ids, err := s.Capture(context.Background(), url)
	if err != nil {
		t.Fatalf("Capture err: %v", err)
	}
	if len(ids) != 1 {
		t.Fatalf("failCard returned %d ids, want 1", len(ids))
	}
	failedCard := st.cards[ids[0]]
	if failedCard.Title != "Analysis failed" {
		t.Errorf("card title = %q, want 'Analysis failed'", failedCard.Title)
	}
	if failedCard.CaptureID == nil {
		t.Fatalf("failed card capture_id is nil, want persisted capture")
	}
	savedCap, err := st.GetCapture(context.Background(), *failedCard.CaptureID)
	if err != nil {
		t.Fatalf("GetCapture: %v", err)
	}
	if savedCap.SourceURL != url {
		t.Errorf("saved capture source_url = %q, want %q", savedCap.SourceURL, url)
	}
}

func TestCaptureDuplicateLinkSkipsAndNotifies(t *testing.T) {
	llm := llmStub(http.StatusOK, `[{"title":"Dup","summary":"s","horizon":"short-term","tags":[],"links":[]}]`)
	defer llm.Close()
	st := newStubStore()
	ch := &stubChannel{}
	s := baseSvc(t, st, ch, llm)
	s.Fetcher = textFetcher()

	raw := "https://example.com/same-post"
	first, err := s.Capture(context.Background(), raw)
	if err != nil || len(first) != 1 {
		t.Fatalf("first Capture = %v, %v; want one id", first, err)
	}
	created := len(ch.notifies)

	second, err := s.Capture(context.Background(), raw)
	if err != nil {
		t.Fatalf("second Capture err: %v", err)
	}
	if len(second) != 0 {
		t.Fatalf("second Capture ids = %v, want none", second)
	}
	if len(ch.notifies) != created+1 {
		t.Fatalf("notifies = %d, want %d (one duplicate notice)", len(ch.notifies), created+1)
	}
	n := ch.notifies[len(ch.notifies)-1]
	if n.Kind != "duplicate" || n.Card.ID != first[0] {
		t.Fatalf("last notify = %+v, want duplicate for card %d", n, first[0])
	}
}

// Re-sharing a link with a fresh caption appends the caption to the existing
// card's note and resurfaces a shelved/dismissed card back to the inbox,
// instead of silently dropping the new text on the floor.
func TestCaptureDuplicateLinkWithCaptionAppendsNote(t *testing.T) {
	llm := llmStub(http.StatusOK, `[{"title":"Dup","summary":"s","horizon":"short-term","tags":[],"links":[]}]`)
	defer llm.Close()
	st := newStubStore()
	ch := &stubChannel{}
	s := baseSvc(t, st, ch, llm)
	s.Fetcher = textFetcher()

	ctx := context.Background()
	url := "https://example.com/same-post"
	ids, err := s.Capture(ctx, url)
	if err != nil || len(ids) != 1 {
		t.Fatalf("first Capture = %v, %v; want one id", ids, err)
	}
	id := ids[0]
	shelved := port.StatusShelved
	if _, err := st.UpdateCard(ctx, id, port.CardPatch{Status: &shelved}); err != nil {
		t.Fatalf("shelve card: %v", err)
	}

	note := "worth another look"
	if ids, err := s.Capture(ctx, url+" "+note); err != nil || len(ids) != 0 {
		t.Fatalf("re-capture = %v, %v; want no new card", ids, err)
	}

	c, err := st.GetCard(ctx, id)
	if err != nil {
		t.Fatalf("GetCard: %v", err)
	}
	if !strings.Contains(c.SourceNote, note) {
		t.Errorf("SourceNote = %q, want it to contain %q", c.SourceNote, note)
	}
	if c.Status != port.StatusInbox {
		t.Errorf("status = %q, want %q (resurfaced)", c.Status, port.StatusInbox)
	}
	n := ch.notifies[len(ch.notifies)-1]
	if n.Kind != "duplicate" || !strings.Contains(n.Text, "note added") {
		t.Errorf("notify = %+v, want duplicate mentioning the appended note", n)
	}
}

func TestCaptureDifferentLinksBothCreate(t *testing.T) {
	llm := llmStub(http.StatusOK, `[{"title":"Idea","summary":"s","horizon":"short-term","tags":[],"links":[]}]`)
	defer llm.Close()
	st := newStubStore()
	ch := &stubChannel{}
	s := baseSvc(t, st, ch, llm)
	s.Fetcher = textFetcher()

	if ids, err := s.Capture(context.Background(), "https://example.com/one"); err != nil || len(ids) != 1 {
		t.Fatalf("first = %v, %v", ids, err)
	}
	if ids, err := s.Capture(context.Background(), "https://example.com/two"); err != nil || len(ids) != 1 {
		t.Fatalf("second = %v, %v; want a new card for a different link", ids, err)
	}
}

func TestCaptureTextSharesNeverDedup(t *testing.T) {
	llm := llmStub(http.StatusOK, `[{"title":"Note","summary":"s","horizon":"short-term","tags":[],"links":[]}]`)
	defer llm.Close()
	st := newStubStore()
	ch := &stubChannel{}
	s := baseSvc(t, st, ch, llm)
	s.Fetcher = textFetcher()

	if ids, err := s.Capture(context.Background(), "just a thought"); err != nil || len(ids) != 1 {
		t.Fatalf("first = %v, %v", ids, err)
	}
	if ids, err := s.Capture(context.Background(), "just a thought"); err != nil || len(ids) != 1 {
		t.Fatalf("second = %v, %v; text shares have no source_url, must not dedup", ids, err)
	}
}

// --- Retry ------------------------------------------------------------------

func TestRetrySuccessUpdatesCard(t *testing.T) {
	fail := llmStub(http.StatusInternalServerError, "")
	defer fail.Close()
	st := newStubStore()
	ch := &stubChannel{}
	s1 := baseSvc(t, st, ch, fail)
	s1.Fetcher = textFetcher()

	raw := "retry me"
	ids, err := s1.Capture(context.Background(), raw)
	if err != nil {
		t.Fatalf("Capture err: %v", err)
	}
	before, err := st.GetCard(context.Background(), ids[0])
	if err != nil || before.Title != "Analysis failed" {
		t.Fatalf("failed card = %+v, err %v", before, err)
	}

	work := llmStub(http.StatusOK, `[{"title":"Fixed","summary":"now works","horizon":"short-term","tags":["t"],"links":[]}]`)
	defer work.Close()
	s2 := baseSvc(t, st, ch, work)
	s2.Fetcher = textFetcher()

	updatedCards, err := s2.Retry(context.Background(), ids[0])
	if err != nil {
		t.Fatalf("Retry err: %v", err)
	}
	if len(updatedCards) != 1 {
		t.Fatalf("updatedCards len = %d, want 1", len(updatedCards))
	}
	updated := updatedCards[0]
	if updated.Title != "Fixed" || updated.Summary != "now works" || updated.Horizon != port.HorizonShortTerm {
		t.Fatalf("updated card = %+v", updated)
	}
	if len(updated.Tags) != 1 || updated.Tags[0] != "t" {
		t.Fatalf("updated tags = %v", updated.Tags)
	}
	if n := len(ch.notifies); n == 0 || ch.notifies[n-1].Kind != "done" {
		t.Fatalf("notifies = %+v, want last done", ch.notifies)
	}
	origCard, err := st.GetCard(context.Background(), ids[0])
	if err != nil {
		t.Fatalf("get original card: %v", err)
	}
	if origCard.Status != port.StatusDismissed {
		t.Fatalf("original card status = %q, want %q", origCard.Status, port.StatusDismissed)
	}
}

func TestRetrySuccessWithSourceURL(t *testing.T) {
	st := newStubStore()
	failedCard, err := st.CreateCard(context.Background(), port.Card{
		Title:      "Analysis failed",
		Summary:    "Analysis failed, see source.",
		SourceURL:  "https://example.com/unique-retry-target",
		SourceNote: "https://example.com/unique-retry-target",
		Status:     port.StatusInbox,
	})
	if err != nil {
		t.Fatalf("CreateCard: %v", err)
	}

	work := llmStub(http.StatusOK, `[{"title":"Retried Success","summary":"retried summary","horizon":"short-term","tags":["fixed"],"links":["https://example.com/unique-retry-target"]}]`)
	defer work.Close()

	ch := &stubChannel{}
	s := baseSvc(t, st, ch, work)
	s.Fetcher = textFetcher()

	updatedCards, err := s.Retry(context.Background(), failedCard.ID)
	if err != nil {
		t.Fatalf("Retry with SourceURL failed: %v", err)
	}
	if len(updatedCards) != 1 {
		t.Fatalf("updatedCards len = %d, want 1", len(updatedCards))
	}
	updated := updatedCards[0]
	if updated.Title != "Retried Success" {
		t.Errorf("updated title = %q, want Retried Success", updated.Title)
	}
	if updated.SourceURL != "https://example.com/unique-retry-target" {
		t.Errorf("updated SourceURL = %q, want https://example.com/unique-retry-target", updated.SourceURL)
	}

	orig, err := st.GetCard(context.Background(), failedCard.ID)
	if err != nil {
		t.Fatalf("GetCard orig: %v", err)
	}
	if orig.Status != port.StatusDismissed {
		t.Errorf("orig status = %q, want dismissed", orig.Status)
	}
	if orig.SourceURL != "" {
		t.Errorf("orig SourceURL = %q, want empty to prevent unique constraint conflict", orig.SourceURL)
	}
}

func TestRetryLinkUsesStoredCaptureText(t *testing.T) {
	st := newStubStore()
	ch := &stubChannel{}

	pageText := "Detailed article content explaining an awesome new open-source database engine."
	pageTitle := "Awesome DB Article"
	pageURL := "https://example.com/awesome-db"

	cap, err := st.CreateCapture(context.Background(), port.Capture{
		Kind:        "link",
		SourceURL:   pageURL,
		Title:       pageTitle,
		Description: "A great article",
		Text:        pageText,
	})
	if err != nil {
		t.Fatalf("CreateCapture: %v", err)
	}

	failedCard, err := st.CreateCard(context.Background(), port.Card{
		CaptureID:  &cap.ID,
		Title:      "Analysis failed",
		Summary:    "Analysis failed, see source.",
		Status:     port.StatusInbox,
		SourceURL:  pageURL,
		SourceNote: pageURL,
	})
	if err != nil {
		t.Fatalf("CreateCard: %v", err)
	}

	var reqBody string
	var reqMu sync.Mutex
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		reqMu.Lock()
		reqBody = string(b)
		reqMu.Unlock()
		fmt.Fprintf(w, `{"choices":[{"message":{"content":%s}}]}`,
			strconv.Quote(`[{"title":"Awesome DB","summary":"Novel database engine","horizon":"short-term","tags":["database"],"links":["https://example.com/awesome-db"]}]`))
	}))
	defer llmSrv.Close()

	fetcherCalled := false
	s := baseSvc(t, st, ch, llmSrv)
	s.Fetcher = stubFetcher{
		recognize: func(raw string) capture.Share {
			fetcherCalled = true
			return capture.Recognize(raw)
		},
		fetch: func(s capture.Share) capture.Fetched {
			fetcherCalled = true
			return capture.Fetched{}
		},
	}

	cards, err := s.Retry(context.Background(), failedCard.ID)
	if err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if fetcherCalled {
		t.Fatalf("fetcher was called, but capture had usable content; should not refetch")
	}
	if len(cards) != 1 {
		t.Fatalf("created cards len = %d, want 1", len(cards))
	}

	reqMu.Lock()
	body := reqBody
	reqMu.Unlock()

	// Acceptance criteria: assert LLM request body contains the page text, not "Analysis failed"
	if !strings.Contains(body, pageText) {
		t.Errorf("LLM request body does not contain page text. Got body:\n%s", body)
	}
	if strings.Contains(body, "Analysis failed") {
		t.Errorf("LLM request body should not contain 'Analysis failed', but found it. Got body:\n%s", body)
	}

	if cards[0].Title != "Awesome DB" {
		t.Errorf("card title = %q, want 'Awesome DB'", cards[0].Title)
	}
	if cards[0].CaptureID == nil || *cards[0].CaptureID != cap.ID {
		t.Errorf("card CaptureID = %v, want %d", cards[0].CaptureID, cap.ID)
	}

	orig, err := st.GetCard(context.Background(), failedCard.ID)
	if err != nil {
		t.Fatalf("GetCard: %v", err)
	}
	if orig.Status != port.StatusDismissed {
		t.Errorf("orig status = %q, want dismissed", orig.Status)
	}
}

func TestRetryMultiIdea(t *testing.T) {
	st := newStubStore()
	ch := &stubChannel{}

	cap, err := st.CreateCapture(context.Background(), port.Capture{
		Kind:      "link",
		SourceURL: "https://example.com/multi-tools",
		Title:     "Three Cool Tools",
		Text:      "Review of Tool 1, Tool 2, and Tool 3 for developers.",
	})
	if err != nil {
		t.Fatalf("CreateCapture: %v", err)
	}

	failedCard, err := st.CreateCard(context.Background(), port.Card{
		CaptureID:  &cap.ID,
		Title:      "Analysis failed",
		Status:     port.StatusInbox,
		SourceURL:  cap.SourceURL,
		SourceNote: cap.SourceURL,
	})
	if err != nil {
		t.Fatalf("CreateCard: %v", err)
	}

	llmJSON := `[
		{"title":"Tool 1","summary":"first tool","horizon":"short-term","tags":["t1"],"links":["https://example.com/tool1"]},
		{"title":"Tool 2","summary":"second tool","horizon":"medium-term","tags":["t2"],"links":["https://example.com/tool2"]},
		{"title":"Tool 3","summary":"third tool","horizon":"long-term","tags":["t3"],"links":["https://example.com/tool3"]}
	]`
	work := llmStub(http.StatusOK, llmJSON)
	defer work.Close()

	s := baseSvc(t, st, ch, work)
	cards, err := s.Retry(context.Background(), failedCard.ID)
	if err != nil {
		t.Fatalf("Retry: %v", err)
	}

	// Acceptance criteria: Multi-idea retry yields N cards
	if len(cards) != 3 {
		t.Fatalf("cards len = %d, want 3", len(cards))
	}
	for i, c := range cards {
		if c.CaptureID == nil || *c.CaptureID != cap.ID {
			t.Errorf("card %d captureID = %v, want %d", i, c.CaptureID, cap.ID)
		}
		stored, err := st.GetCard(context.Background(), c.ID)
		if err != nil || stored.Title != c.Title {
			t.Errorf("stored card %d mismatch: %+v, %v", i, stored, err)
		}
	}

	// Notifications: one "done" per created card
	doneCount := 0
	for _, n := range ch.notifies {
		if n.Kind == "done" {
			doneCount++
		}
	}
	if doneCount != 3 {
		t.Errorf("done notifications = %d, want 3", doneCount)
	}

	orig, _ := st.GetCard(context.Background(), failedCard.ID)
	if orig.Status != port.StatusDismissed {
		t.Errorf("original status = %q, want dismissed", orig.Status)
	}
}

func TestRetryContentMissingRefetchesURL(t *testing.T) {
	st := newStubStore()
	ch := &stubChannel{}

	targetURL := "https://example.com/empty-capture-refetch"
	cap, err := st.CreateCapture(context.Background(), port.Capture{
		Kind:      "link",
		SourceURL: targetURL,
		// All content fields empty (Text, Transcript, ImageDigest, Description)
	})
	if err != nil {
		t.Fatalf("CreateCapture: %v", err)
	}

	failedCard, err := st.CreateCard(context.Background(), port.Card{
		CaptureID:  &cap.ID,
		Title:      "Analysis failed",
		Status:     port.StatusInbox,
		SourceURL:  targetURL,
		SourceNote: targetURL,
	})
	if err != nil {
		t.Fatalf("CreateCard: %v", err)
	}

	var reqBody string
	var reqMu sync.Mutex
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		reqMu.Lock()
		reqBody = string(b)
		reqMu.Unlock()
		fmt.Fprintf(w, `{"choices":[{"message":{"content":%s}}]}`,
			strconv.Quote(`[{"title":"Refetched Article","summary":"Freshly fetched content","horizon":"short-term","tags":[],"links":[]}]`))
	}))
	defer llmSrv.Close()

	fetcherCalled := false
	s := baseSvc(t, st, ch, llmSrv)
	s.Fetcher = stubFetcher{
		recognize: capture.Recognize,
		fetch: func(sh capture.Share) capture.Fetched {
			fetcherCalled = true
			return capture.Fetched{
				Kind:  "link",
				URL:   sh.URL,
				Title: "Freshly Fetched Headline",
				Text:  "Freshly fetched body text from website.",
			}
		},
		mediaMeta: func(sh capture.Share) capture.Fetched {
			return capture.Fetched{}
		},
	}

	cards, err := s.Retry(context.Background(), failedCard.ID)
	if err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if !fetcherCalled {
		t.Fatalf("fetcher was not called; expected refetch because capture content was empty")
	}
	if len(cards) != 1 {
		t.Fatalf("cards len = %d, want 1", len(cards))
	}

	// Verify stored capture was updated
	updatedCap, err := st.GetCapture(context.Background(), cap.ID)
	if err != nil {
		t.Fatalf("GetCapture: %v", err)
	}
	if updatedCap.Text != "Freshly fetched body text from website." {
		t.Errorf("updated capture Text = %q, want freshly fetched text", updatedCap.Text)
	}
	if updatedCap.Title != "Freshly Fetched Headline" {
		t.Errorf("updated capture Title = %q, want freshly fetched title", updatedCap.Title)
	}

	reqMu.Lock()
	body := reqBody
	reqMu.Unlock()
	if !strings.Contains(body, "Freshly fetched body text from website.") {
		t.Errorf("LLM prompt did not contain refetched text. Prompt body:\n%s", body)
	}
	if strings.Contains(body, "Analysis failed") {
		t.Errorf("LLM prompt should not contain 'Analysis failed'")
	}
}

func TestRetryNothingAvailable(t *testing.T) {
	st := newStubStore()
	ch := &stubChannel{}

	// Capture with no content and no URL
	cap, err := st.CreateCapture(context.Background(), port.Capture{
		Kind:      "link",
		SourceURL: "",
	})
	if err != nil {
		t.Fatalf("CreateCapture: %v", err)
	}

	failedCard, err := st.CreateCard(context.Background(), port.Card{
		CaptureID:  &cap.ID,
		Title:      "Analysis failed",
		Summary:    "Analysis failed, see source.",
		Status:     port.StatusInbox,
		SourceURL:  "",
		SourceNote: "",
	})
	if err != nil {
		t.Fatalf("CreateCard: %v", err)
	}

	llmCalled := false
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		llmCalled = true
		w.WriteHeader(http.StatusOK)
	}))
	defer llmSrv.Close()

	s := baseSvc(t, st, ch, llmSrv)
	s.Fetcher = stubFetcher{
		recognize: func(raw string) capture.Share {
			t.Fatalf("fetcher should not be called")
			return capture.Share{}
		},
	}

	cards, err := s.Retry(context.Background(), failedCard.ID)
	// Acceptance criteria: Retry on a capture with no content and no URL returns an error and leaves state unchanged
	if err == nil {
		t.Fatalf("expected error for nothing available, got nil")
	}
	if !errors.Is(err, ErrNothingToReanalyze) && !strings.Contains(err.Error(), "nothing to re-analyze") {
		t.Errorf("err = %v, want 'nothing to re-analyze'", err)
	}
	if len(cards) != 0 {
		t.Errorf("cards len = %d, want 0", len(cards))
	}
	if llmCalled {
		t.Errorf("LLM should not be called")
	}

	// State unchanged
	cardAfter, err := st.GetCard(context.Background(), failedCard.ID)
	if err != nil {
		t.Fatalf("GetCard: %v", err)
	}
	if cardAfter.Status != port.StatusInbox || cardAfter.Title != "Analysis failed" {
		t.Errorf("card state was modified: %+v", cardAfter)
	}
	if len(ch.notifies) != 0 {
		t.Errorf("expected 0 notifications, got %d", len(ch.notifies))
	}
}

func TestRetryLegacyCardWithoutCapture(t *testing.T) {
	st := newStubStore()
	ch := &stubChannel{}

	targetURL := "https://example.com/legacy-article"
	failedCard, err := st.CreateCard(context.Background(), port.Card{
		CaptureID:  nil,
		Title:      "Analysis failed",
		Summary:    "Analysis failed, see source.",
		Status:     port.StatusInbox,
		SourceURL:  targetURL,
		SourceNote: targetURL,
	})
	if err != nil {
		t.Fatalf("CreateCard: %v", err)
	}

	llmJSON := `[{"title":"Legacy Result","summary":"analyzed legacy source","horizon":"short-term","tags":["legacy"],"links":["https://example.com/legacy-article"]}]`
	work := llmStub(http.StatusOK, llmJSON)
	defer work.Close()

	fetcherCalled := false
	s := baseSvc(t, st, ch, work)
	s.Fetcher = stubFetcher{
		recognize: capture.Recognize,
		fetch: func(sh capture.Share) capture.Fetched {
			fetcherCalled = true
			return capture.Fetched{
				Kind:  "link",
				URL:   sh.URL,
				Title: "Legacy Web Article",
				Text:  "Legacy web article body extracted from HTTP.",
			}
		},
		mediaMeta: func(sh capture.Share) capture.Fetched {
			return capture.Fetched{}
		},
	}

	cards, err := s.Retry(context.Background(), failedCard.ID)
	if err != nil {
		t.Fatalf("Retry: %v", err)
	}
	if !fetcherCalled {
		t.Fatalf("fetcher was not called; legacy card without capture should re-fetch source_url")
	}
	if len(cards) != 1 {
		t.Fatalf("cards len = %d, want 1", len(cards))
	}
	if cards[0].Title != "Legacy Result" {
		t.Errorf("title = %q, want 'Legacy Result'", cards[0].Title)
	}
	if cards[0].CaptureID == nil {
		t.Errorf("retried card should be linked to newly created capture")
	} else {
		cap, err := st.GetCapture(context.Background(), *cards[0].CaptureID)
		if err != nil {
			t.Errorf("failed to get created capture: %v", err)
		}
		if cap.SourceURL != targetURL {
			t.Errorf("capture URL = %q, want %q", cap.SourceURL, targetURL)
		}
		if cap.Text != "Legacy web article body extracted from HTTP." {
			t.Errorf("capture text = %q, want extracted text", cap.Text)
		}
	}

	orig, _ := st.GetCard(context.Background(), failedCard.ID)
	if orig.Status != port.StatusDismissed {
		t.Errorf("original status = %q, want dismissed", orig.Status)
	}
}

// --- Research ---------------------------------------------------------------

func TestResearchSuccessNotifyDone(t *testing.T) {
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "source text here")
	}))
	defer src.Close()
	search := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"results":[{"url":%q}]}`, src.URL)
	}))
	defer search.Close()
	llm := researchLLM()
	defer llm.Close()

	st := newStubStore()
	st.cards[7] = port.Card{ID: 7, Title: "T", Summary: "S"}
	ch := &stubChannel{}
	s := baseSvc(t, st, ch, llm)
	r := research.New(config.Config{SearchURL: search.URL}, analyzeClient(llm))
	r.Timeout = 5 * time.Second
	s.Runner = r

	if err := s.Research(context.Background(), 7); err != nil {
		t.Fatalf("Research err: %v", err)
	}
	row, err := st.GetResearch(context.Background(), 1)
	if err != nil {
		t.Fatalf("GetResearch: %v", err)
	}
	if row.Status != "done" || strings.TrimSpace(row.Findings) == "" {
		t.Fatalf("row = %+v", row)
	}
	n := ch.notifies[len(ch.notifies)-1]
	if n.Kind != "research_done" || n.Text != "Research complete" {
		t.Fatalf("notify = %+v", n)
	}
	if n.Res == nil || n.Res.Status != "done" {
		t.Fatalf("notify.Res = %+v, want done row", n.Res)
	}
}

func TestResearchFailNotifyFailed(t *testing.T) {
	llm := llmStub(http.StatusInternalServerError, "")
	defer llm.Close()
	st := newStubStore()
	st.cards[7] = port.Card{ID: 7, Title: "T", Summary: "S"}
	ch := &stubChannel{}
	s := baseSvc(t, st, ch, llm)

	if err := s.Research(context.Background(), 7); err == nil {
		t.Fatal("Research err = nil, want run error")
	}
	row, err := st.GetResearch(context.Background(), 1)
	if err != nil {
		t.Fatalf("GetResearch: %v", err)
	}
	if row.Status != "failed" || row.Error == "" {
		t.Fatalf("row = %+v", row)
	}
	n := ch.notifies[len(ch.notifies)-1]
	if n.Kind != "research_failed" || n.Text == "" {
		t.Fatalf("notify = %+v", n)
	}
	if n.Res == nil || n.Res.Status != "failed" {
		t.Fatalf("notify.Res = %+v, want failed row", n.Res)
	}
}

func TestResearchBlockedWhileActive(t *testing.T) {
	llm := llmStub(http.StatusInternalServerError, "")
	defer llm.Close()
	st := newStubStore()
	st.cards[7] = port.Card{ID: 7, Title: "T", Summary: "S"}
	if _, err := st.CreateResearch(context.Background(), 7, "q"); err != nil {
		t.Fatalf("seed research: %v", err)
	}
	ch := &stubChannel{}
	s := baseSvc(t, st, ch, llm)

	if err := s.Research(context.Background(), 7); !errors.Is(err, port.ErrResearchActive) {
		t.Fatalf("Research err = %v, want ErrResearchActive", err)
	}
	if len(st.researches) != 1 {
		t.Fatalf("research rows = %d, want 1 (no second row)", len(st.researches))
	}
	if len(ch.notifies) != 0 {
		t.Fatalf("notifies = %+v, want none", ch.notifies)
	}
}

func TestResearchAllowedAfterFinished(t *testing.T) {
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "source text here")
	}))
	defer src.Close()
	search := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"results":[{"url":%q}]}`, src.URL)
	}))
	defer search.Close()
	llm := researchLLM()
	defer llm.Close()

	st := newStubStore()
	st.cards[7] = port.Card{ID: 7, Title: "T", Summary: "S"}
	ch := &stubChannel{}
	s := baseSvc(t, st, ch, llm)
	r := research.New(config.Config{SearchURL: search.URL}, analyzeClient(llm))
	s.Runner = r

	if err := s.Research(context.Background(), 7); err != nil {
		t.Fatalf("first Research: %v", err)
	}
	// finished (done) row must not block a later pass
	if err := s.Research(context.Background(), 7); err != nil {
		t.Fatalf("second Research after done: %v", err)
	}
	if len(st.researches) != 2 {
		t.Fatalf("research rows = %d, want 2", len(st.researches))
	}
}

// --- fetchContent merge ------------------------------------------------------

// A plain Fetch layered over empty MediaMeta must not lose extraction
// warnings, a transcript, or an image digest: those are the fields the
// analyzer qualifies the card from.
func TestFetchContentMergeKeepsNotes(t *testing.T) {
	share := capture.Share{Kind: capture.KindLink, URL: "https://example.com/x"}
	s := &Service{Fetcher: stubFetcher{
		recognize: func(string) capture.Share { return share },
		// MediaMeta came back with no description and no text, which is what
		// triggers the merge in fetchContent.
		mediaMeta: func(capture.Share) capture.Fetched {
			return capture.Fetched{Kind: capture.KindLink, URL: share.URL, Notes: []string{"yt-dlp: gated, no metadata"}}
		},
		fetch: func(capture.Share) capture.Fetched {
			return capture.Fetched{
				Kind:        capture.KindLink,
				URL:         share.URL,
				Text:        "extracted body",
				Transcript:  "spoken words",
				ImageDigest: "sha256:abc",
				Notes:       []string{"login wall, fell back to plain fetch"},
			}
		},
	}}

	f := s.fetchContent(share)
	if f.Text != "extracted body" || f.Transcript != "spoken words" || f.ImageDigest != "sha256:abc" {
		t.Errorf("merged content lost: %+v", f)
	}
	want := []string{"yt-dlp: gated, no metadata", "login wall, fell back to plain fetch"}
	if len(f.Notes) != len(want) {
		t.Fatalf("Notes = %q, want %q", f.Notes, want)
	}
	for i, n := range want {
		if f.Notes[i] != n {
			t.Errorf("Notes[%d] = %q, want %q", i, f.Notes[i], n)
		}
	}
}

func TestCaptureShareAudioTranscribes(t *testing.T) {
	spy := &promptSpy{}
	s := baseSvc(t, newStubStore(), &stubChannel{}, spy.server(t))
	s.Fetcher = stubFetcher{}
	s.ASR = &fakeASR{text: "the spoken words of the voice note"}
	s.UploadDir = ""

	ids, err := s.CaptureShare(context.Background(), capture.Share{
		Kind:    capture.KindAudio,
		Caption: "my idea",
		Files:   []capture.File{{Name: "v.ogg", Mime: "audio/ogg", Data: []byte("OggS")}},
	})
	if err != nil {
		t.Fatalf("CaptureShare: %v", err)
	}
	if len(ids) != 1 {
		t.Fatalf("ids = %v, want one card", ids)
	}
	if !strings.Contains(spy.last(), "the spoken words of the voice note") {
		t.Errorf("transcript never reached the prompt:\n%s", spy.last())
	}
}

func TestCaptureShareImageUsesVision(t *testing.T) {
	spy := &promptSpy{}
	s := baseSvc(t, newStubStore(), &stubChannel{}, spy.server(t))
	s.Fetcher = stubFetcher{}
	s.Vision = &fakeVision{digest: "a chart of quarterly revenue by quarter"}

	_, err := s.CaptureShare(context.Background(), capture.Share{
		Kind:  capture.KindImage,
		Files: []capture.File{{Name: "c.png", Mime: "image/png", Data: []byte("\x89PNG")}},
	})
	if err != nil {
		t.Fatalf("CaptureShare: %v", err)
	}
	if !strings.Contains(spy.last(), "quarterly revenue") {
		t.Errorf("image digest never reached the prompt:\n%s", spy.last())
	}
}

func TestCaptureShareVideoWithoutFFmpegStillCreatesCard(t *testing.T) {
	spy := &promptSpy{}
	s := baseSvc(t, newStubStore(), &stubChannel{}, spy.server(t))
	s.Fetcher = stubFetcher{}
	s.FFmpegBin = ""

	ids, err := s.CaptureShare(context.Background(), capture.Share{
		Kind:  capture.KindVideo,
		Files: []capture.File{{Name: "v.mp4", Mime: "video/mp4", Data: []byte("\x00\x00\x00\x20ftyp")}},
	})
	if err != nil {
		t.Fatalf("CaptureShare: %v", err)
	}
	if len(ids) != 1 {
		t.Fatalf("ids = %v, want the card to still be created", ids)
	}
	if !strings.Contains(spy.last(), "video: audio extraction unavailable") {
		t.Errorf("missing ffmpeg note in prompt:\n%s", spy.last())
	}
}

// Review Focus: a YouTube link with no subtitles must still produce a card
// carrying the note, never a fabricated transcript and never an empty card.
func TestCaptureShareVideoNoSubtitlesNotesAndKeepsTitle(t *testing.T) {
	spy := &promptSpy{}
	s := baseSvc(t, newStubStore(), &stubChannel{}, spy.server(t))
	s.Fetcher = stubFetcher{
		mediaMeta: func(sh capture.Share) capture.Fetched {
			return capture.Fetched{
				Kind: sh.Kind, URL: sh.URL,
				Title: "A talk about Go", Description: "the description",
			}
		},
		subtitles: func(capture.Share) string { return "" },
	}
	ids, err := s.CaptureShare(context.Background(),
		capture.Share{Kind: capture.KindLink, URL: "https://www.youtube.com/watch?v=abc"})
	if err != nil {
		t.Fatalf("CaptureShare: %v", err)
	}
	if len(ids) != 1 {
		t.Fatalf("ids = %v, want a card despite no subtitles", ids)
	}
	p := spy.last()
	if !strings.Contains(p, "no transcript available") {
		t.Errorf("missing transcript note:\n%s", p)
	}
	if !strings.Contains(p, "A talk about Go") {
		t.Errorf("title was dropped:\n%s", p)
	}
	if strings.Contains(p, "TRANSCRIPT: the actual") {
		t.Error("a transcript was fabricated")
	}
}

// Review Focus: an unreachable whisper degrades to a note, not a failure.
func TestCaptureShareAudioASRFailureNotes(t *testing.T) {
	spy := &promptSpy{}
	s := baseSvc(t, newStubStore(), &stubChannel{}, spy.server(t))
	s.Fetcher = stubFetcher{}
	s.ASR = &fakeASR{text: ""}
	ids, err := s.CaptureShare(context.Background(), capture.Share{
		Kind:  capture.KindAudio,
		Files: []capture.File{{Name: "v.ogg", Mime: "audio/ogg", Data: []byte("OggS")}},
	})
	if err != nil {
		t.Fatalf("CaptureShare: %v", err)
	}
	if len(ids) != 1 {
		t.Fatalf("ids = %v, want the card to still be created", ids)
	}
	if !strings.Contains(spy.last(), "audio not transcribed") {
		t.Errorf("missing ASR note:\n%s", spy.last())
	}
}

func TestPersistUploadDeduplicatesByContent(t *testing.T) {
	dir := t.TempDir()
	s := &Service{UploadDir: dir, Logf: t.Logf}
	f := capture.File{Name: "photo.jpg", Mime: "image/jpeg", Data: []byte("same-bytes")}
	a := s.persistUpload(f)
	b := s.persistUpload(capture.File{Name: "other-name.jpg", Mime: "image/jpeg", Data: []byte("same-bytes")})
	if a == "" || a != b {
		t.Errorf("persistUpload names %q and %q for identical content, want one name", a, b)
	}
	if a == "" {
		t.Fatal("no name returned")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("wrote %d files, want 1", len(entries))
	}
}

func TestGoResearch(t *testing.T) {
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "source text here")
	}))
	defer src.Close()
	search := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"results":[{"url":%q}]}`, src.URL)
	}))
	defer search.Close()
	llm := researchLLM()
	defer llm.Close()

	st := newStubStore()
	c, _ := st.CreateCard(context.Background(), port.Card{Title: "Card for GoResearch"})
	ch := &stubChannel{}
	s := baseSvc(t, st, ch, llm)
	r := research.New(config.Config{SearchURL: search.URL}, analyzeClient(llm))
	r.Timeout = 5 * time.Second
	s.Runner = r

	ctx := context.Background()
	s.GoResearch(ctx, c.ID)
	s.WG.Wait()

	if len(st.researches) != 1 {
		t.Fatalf("expected 1 research row, got %d", len(st.researches))
	}
	resRow := st.researches[1]
	if resRow.Status != "done" {
		t.Fatalf("status = %q, want done", resRow.Status)
	}
}

func TestGoResearchDetachesTransientContext(t *testing.T) {
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "source text here")
	}))
	defer src.Close()
	search := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"results":[{"url":%q}]}`, src.URL)
	}))
	defer search.Close()
	llm := researchLLM()
	defer llm.Close()

	st := newStubStore()
	c, _ := st.CreateCard(context.Background(), port.Card{Title: "Card for GoResearch with transient cancel"})
	ch := &stubChannel{}
	s := baseSvc(t, st, ch, llm)
	r := research.New(config.Config{SearchURL: search.URL}, analyzeClient(llm))
	r.Timeout = 5 * time.Second
	s.Runner = r

	// Simulate a transient request context that is cancelled immediately upon returning
	ctx, cancel := context.WithCancel(context.Background())
	s.GoResearch(ctx, c.ID)
	cancel() // Cancelled immediately!

	s.WG.Wait()

	if len(st.researches) != 1 {
		t.Fatalf("expected 1 research row, got %d", len(st.researches))
	}
	resRow := st.researches[1]
	if resRow.Status != "done" {
		t.Fatalf("status = %q, want done, got %q (err: %s)", resRow.Status, resRow.Status, resRow.Error)
	}
}

func TestReadTextFileAndStripHTML(t *testing.T) {
	// Plain text
	txt, ok := readTextFile(capture.File{
		Name: "test.txt", Mime: "text/plain", Data: []byte("Hello plain text"),
	})
	if !ok || txt != "Hello plain text" {
		t.Fatalf("plain text = %q, %v", txt, ok)
	}

	// HTML stripping scripts, styles, tags
	htmlData := "<html><head><script>alert('xss');</script><style>body { color: red; }</style></head><body><h1>Hello</h1> <p>World</p></body></html>"
	txt, ok = readTextFile(capture.File{
		Name: "page.html", Mime: "text/html", Data: []byte(htmlData),
	})
	if !ok {
		t.Fatalf("html expected ok")
	}
	if strings.Contains(txt, "alert") || strings.Contains(txt, "color") || !strings.Contains(txt, "Hello") || !strings.Contains(txt, "World") {
		t.Fatalf("stripped html unexpected: %q", txt)
	}

	// Non-text
	_, ok = readTextFile(capture.File{
		Name: "img.png", Mime: "image/png", Data: []byte("\x89PNG\r\n"),
	})
	if ok {
		t.Fatalf("image/png should not be text")
	}

	// Truncation over 4000 characters
	longText := strings.Repeat("A", 5000)
	txt, ok = readTextFile(capture.File{
		Name: "long.txt", Mime: "text/plain", Data: []byte(longText),
	})
	if !ok || len(txt) != 4000 {
		t.Fatalf("expected 4000 length, got %d", len(txt))
	}
}

func TestClipText(t *testing.T) {
	if got := clipText("short", 10); got != "short" {
		t.Errorf("clipText(short, 10) = %q", got)
	}
	if got := clipText("longer than five", 5); got != "longe" {
		t.Errorf("clipText(longer than five, 5) = %q", got)
	}
}

func TestResolveMediaEdgeCases(t *testing.T) {
	llm := llmStub(http.StatusOK, `{"cards":[{"title":"T","summary":"S"}]}`)
	defer llm.Close()
	st := newStubStore()
	s := baseSvc(t, st, &stubChannel{}, llm)

	ctx := context.Background()

	// 1. Empty files slice
	f := s.resolveMedia(ctx, capture.Share{Kind: capture.KindFile, Files: nil})
	if len(f.Notes) == 0 || f.Notes[0] != "no file content received" {
		t.Fatalf("expected 'no file content received', got %v", f.Notes)
	}

	// 2. PDF file
	f = s.resolveMedia(ctx, capture.Share{
		Kind:  capture.KindFile,
		Files: []capture.File{{Name: "doc.pdf", Mime: "application/pdf", Data: []byte("%PDF-1.4")}},
	})
	if len(f.Notes) == 0 || f.Notes[0] != "pdf: text not extracted" {
		t.Fatalf("expected 'pdf: text not extracted', got %v", f.Notes)
	}

	// 3. Binary file
	f = s.resolveMedia(ctx, capture.Share{
		Kind:  capture.KindFile,
		Files: []capture.File{{Name: "bin.dat", Mime: "application/octet-stream", Data: []byte{0x00, 0x01}}},
	})
	if len(f.Notes) == 0 || f.Notes[0] != "file: content not extractable" {
		t.Fatalf("expected 'file: content not extractable', got %v", f.Notes)
	}

	// 4. Image with Vision = nil
	sNoVision := baseSvc(t, st, &stubChannel{}, llm)
	sNoVision.Vision = nil
	f = sNoVision.resolveMedia(ctx, capture.Share{
		Kind:  capture.KindImage,
		Files: []capture.File{{Name: "img.jpg", Mime: "image/jpeg", Data: []byte("jpg")}},
	})
	if len(f.Notes) == 0 || f.Notes[0] != "image unreadable" {
		t.Fatalf("expected 'image unreadable', got %v", f.Notes)
	}

	// 5. Audio with ASR = nil
	sNoASR := baseSvc(t, st, &stubChannel{}, llm)
	sNoASR.ASR = nil
	f = sNoASR.resolveMedia(ctx, capture.Share{
		Kind:  capture.KindAudio,
		Files: []capture.File{{Name: "a.mp3", Mime: "audio/mp3", Data: []byte("mp3")}},
	})
	if len(f.Notes) == 0 || f.Notes[0] != "audio not transcribed" {
		t.Fatalf("expected 'audio not transcribed', got %v", f.Notes)
	}
}

func TestDuplicateCardShelvedOrDismissedRestoresInbox(t *testing.T) {
	spy := &promptSpy{}
	llm := spy.server(t)
	defer llm.Close()

	for _, initialStatus := range []string{port.StatusShelved, port.StatusDismissed} {
		st := newStubStore()
		existing, err := st.CreateCard(context.Background(), port.Card{
			Title:      "Initial Card",
			SourceURL:  "https://example.com/unique-url",
			SourceNote: "initial note",
			Status:     initialStatus,
		})
		if err != nil {
			t.Fatalf("CreateCard: %v", err)
		}

		ch := &stubChannel{}
		s := baseSvc(t, st, ch, llm)
		s.Fetcher = textFetcher()

		// Sharing the same URL with a caption note
		_, err = s.CaptureShare(context.Background(), capture.Share{
			Kind:    capture.KindLink,
			URL:     "https://example.com/unique-url",
			Caption: "added second thought",
		})
		if err != nil {
			t.Fatalf("CaptureShare: %v", err)
		}

		updated, err := st.GetCard(context.Background(), existing.ID)
		if err != nil {
			t.Fatalf("GetCard: %v", err)
		}

		if updated.Status != port.StatusInbox {
			t.Errorf("card from %s should be restored to %s, got %s",
				initialStatus, port.StatusInbox, updated.Status)
		}
		if !strings.Contains(updated.SourceNote, "added second thought") {
			t.Errorf("note not appended: %s", updated.SourceNote)
		}
	}
}

func TestFFmpegBinConfig(t *testing.T) {
	// SPARKKEEP_FFMPEG_BIN env override
	t.Setenv("SPARKKEEP_FFMPEG_BIN", "/custom/ffmpeg")
	if bin := ffmpegBin(config.Config{}); bin != "/custom/ffmpeg" {
		t.Errorf("ffmpegBin with env = %q, want /custom/ffmpeg", bin)
	}

	t.Setenv("SPARKKEEP_FFMPEG_BIN", "")
	// If candidate not found
	bin := ffmpegBin(config.Config{FFmpegBin: "/nonexistent/binary"})
	// Could be empty or "ffmpeg" if installed on host
	_ = bin
}

func TestReloadChannels_DynamicallyUpdatesHub(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st := newStubStore()
	hub := channel.NewHub(t.Logf)
	svc := &Service{
		Store:   st,
		Hub:     hub,
		Channel: hub,
		Logf:    t.Logf,
		ctx:     ctx,
	}

	// 1. Initial reload: store is empty, hub should have 0 adapters
	if err := svc.ReloadChannels(ctx); err != nil {
		t.Fatalf("ReloadChannels: %v", err)
	}
	if len(hub.Adapters()) != 0 {
		t.Fatalf("expected 0 adapters, got %d", len(hub.Adapters()))
	}

	// 2. Configure Telegram credentials
	_ = st.SetSetting(ctx, "tg_token", "test-tg-token")
	_ = st.SetSetting(ctx, "tg_chat_id", "123456")
	if err := svc.ReloadChannels(ctx); err != nil {
		t.Fatalf("ReloadChannels: %v", err)
	}
	tgAdp, ok := hub.Get("telegram")
	if !ok || tgAdp == nil {
		t.Fatalf("expected telegram adapter to be registered in hub")
	}

	// 3. Configure OpenClaw credentials
	_ = st.SetSetting(ctx, "openclaw_url", "http://localhost:18789")
	_ = st.SetSetting(ctx, "openclaw_token", "claw-secret")
	_ = st.SetSetting(ctx, "openclaw_enabled", "true")
	if err := svc.ReloadChannels(ctx); err != nil {
		t.Fatalf("ReloadChannels: %v", err)
	}
	ocAdp, ok := hub.Get("openclaw")
	if !ok || ocAdp == nil {
		t.Fatalf("expected openclaw adapter to be registered in hub")
	}

	// 4. Configure Discord credentials
	_ = st.SetSetting(ctx, "discord_token", "dc-bot-token")
	_ = st.SetSetting(ctx, "discord_channel_id", "11223344")
	if err := svc.ReloadChannels(ctx); err != nil {
		t.Fatalf("ReloadChannels: %v", err)
	}
	dcAdp, ok := hub.Get("discord")
	if !ok || dcAdp == nil {
		t.Fatalf("expected discord adapter to be registered in hub")
	}

	// 5. Configure Slack credentials
	_ = st.SetSetting(ctx, "slack_webhook_url", "https://hooks.slack.com/services/T/B/X")
	if err := svc.ReloadChannels(ctx); err != nil {
		t.Fatalf("ReloadChannels: %v", err)
	}
	slAdp, ok := hub.Get("slack")
	if !ok || slAdp == nil {
		t.Fatalf("expected slack adapter to be registered in hub")
	}
	if len(hub.Adapters()) != 4 {
		t.Fatalf("expected 4 adapters registered, got %d", len(hub.Adapters()))
	}

	// 6. Dynamically clear Telegram and Slack credentials -> should unregister from hub
	_ = st.SetSetting(ctx, "tg_token", "")
	_ = st.SetSetting(ctx, "slack_webhook_url", "")
	if err := svc.ReloadChannels(ctx); err != nil {
		t.Fatalf("ReloadChannels: %v", err)
	}
	if _, ok := hub.Get("telegram"); ok {
		t.Errorf("expected telegram to be unregistered after token cleared")
	}
	if _, ok := hub.Get("slack"); ok {
		t.Errorf("expected slack to be unregistered after webhook cleared")
	}
	if _, ok := hub.Get("openclaw"); !ok {
		t.Errorf("expected openclaw to remain registered")
	}
	if _, ok := hub.Get("discord"); !ok {
		t.Errorf("expected discord to remain registered")
	}

	// 7. Disable OpenClaw -> should unregister
	_ = st.SetSetting(ctx, "openclaw_enabled", "false")
	if err := svc.ReloadChannels(ctx); err != nil {
		t.Fatalf("ReloadChannels: %v", err)
	}
	if _, ok := hub.Get("openclaw"); ok {
		t.Errorf("expected openclaw to be unregistered when disabled")
	}

	// 8. Remove Discord channel ID -> should unregister
	_ = st.SetSetting(ctx, "discord_channel_id", "")
	if err := svc.ReloadChannels(ctx); err != nil {
		t.Fatalf("ReloadChannels: %v", err)
	}
	if _, ok := hub.Get("discord"); ok {
		t.Errorf("expected discord to be unregistered when channel ID is empty")
	}
	if len(hub.Adapters()) != 0 {
		t.Fatalf("expected 0 adapters left, got %d", len(hub.Adapters()))
	}
}

func TestService_CardMutationPipeline(t *testing.T) {
	ctx := context.Background()
	st := newStubStore()
	c1, _ := st.CreateCard(ctx, port.Card{Title: "Card 1", Status: port.StatusInbox, Horizon: "short-term"})
	c2, _ := st.CreateCard(ctx, port.Card{Title: "Card 2", Status: "doing", Horizon: "medium-term"})

	var webhookEvents []string
	var webhookMu sync.Mutex
	whServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload webhook.Payload
		if err := json.NewDecoder(r.Body).Decode(&payload); err == nil {
			webhookMu.Lock()
			webhookEvents = append(webhookEvents, string(payload.Event))
			webhookMu.Unlock()
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer whServer.Close()

	_ = st.SetSetting(ctx, "webhook_url", whServer.URL)
	dispatcher := webhook.NewDispatcher(st, nil)

	svc := &Service{
		Store:   st,
		Webhook: dispatcher,
		Logf:    t.Logf,
	}

	// 1. UpdateCard
	newStatus := port.StatusDone
	newHorizon := "lifetime"
	updated, err := svc.UpdateCard(ctx, c1.ID, port.CardPatch{Status: &newStatus, Horizon: &newHorizon})
	if err != nil {
		t.Fatalf("UpdateCard failed: %v", err)
	}
	if updated.Status != port.StatusDone || updated.Horizon != "lifetime" {
		t.Fatalf("expected status=done horizon=lifetime, got status=%s horizon=%s", updated.Status, updated.Horizon)
	}

	// Wait briefly for async webhook dispatch
	time.Sleep(50 * time.Millisecond)
	webhookMu.Lock()
	foundUpdate := false
	for _, ev := range webhookEvents {
		if ev == "card.updated" {
			foundUpdate = true
			break
		}
	}
	webhookMu.Unlock()
	if !foundUpdate {
		t.Errorf("expected card.updated webhook event on UpdateCard")
	}

	// 2. SetCardTags (tests normalization and deduplication)
	if err := svc.SetCardTags(ctx, c1.ID, []string{"AI", " ai ", "Tool", "TOOL", ""}); err != nil {
		t.Fatalf("SetCardTags failed: %v", err)
	}
	fetched, _ := svc.GetCard(ctx, c1.ID)
	if len(fetched.Tags) != 2 || fetched.Tags[0] != "ai" || fetched.Tags[1] != "tool" {
		t.Fatalf("expected tags [ai, tool], got %v", fetched.Tags)
	}

	// 3. AddCardComment
	cmt, err := svc.AddCardComment(ctx, c1.ID, "A test comment")
	if err != nil {
		t.Fatalf("AddCardComment failed: %v", err)
	}
	if cmt.Content != "A test comment" {
		t.Errorf("expected comment content 'A test comment', got %q", cmt.Content)
	}
	if _, err := svc.AddCardComment(ctx, c1.ID, "   "); err == nil {
		t.Errorf("expected error on empty comment content")
	}

	// 4. LinkChannelMessage and GetCardIDByChannelMessage
	if err := svc.LinkChannelMessage(ctx, "telegram", "msg_999", c1.ID); err != nil {
		t.Fatalf("LinkChannelMessage failed: %v", err)
	}
	matchedID, err := svc.GetCardIDByChannelMessage(ctx, "telegram", "msg_999")
	if err != nil {
		t.Fatalf("GetCardIDByChannelMessage failed: %v", err)
	}
	if matchedID != c1.ID {
		t.Fatalf("expected cardID %d, got %d", c1.ID, matchedID)
	}

	// 5. ShelveStaleCards
	shelvedCount, err := svc.ShelveStaleCards(ctx, 30)
	if err != nil {
		t.Fatalf("ShelveStaleCards failed: %v", err)
	}
	if shelvedCount != 1 { // c2 was doing, c1 is done
		t.Errorf("expected 1 card shelved, got %d", shelvedCount)
	}
	c2Fetched, _ := svc.GetCard(ctx, c2.ID)
	if c2Fetched.Status != "shelved" {
		t.Errorf("expected c2 status to be shelved, got %s", c2Fetched.Status)
	}

	// 6. HasActiveResearch, ListPlaybooks, GetPlaybook
	active, err := svc.HasActiveResearch(ctx, c1.ID)
	if err != nil || active {
		t.Errorf("expected active=false, err=nil, got active=%v err=%v", active, err)
	}
	pbs, err := svc.ListPlaybooks(ctx)
	if err != nil || len(pbs) == 0 {
		t.Errorf("expected playbooks list, got pbs=%v err=%v", pbs, err)
	}
	pb, err := svc.GetPlaybook(ctx, 1)
	if err != nil || pb.ID != 1 {
		t.Errorf("expected playbook ID=1, got pb=%v err=%v", pb, err)
	}
}

func TestRetrySubjectCardInPlace(t *testing.T) {
	st := newStubStore()
	ch := &stubChannel{}

	subjectCard, err := st.CreateCard(context.Background(), port.Card{
		Title:         "Decentralized State Machines",
		Summary:       "Exploring raft-based CRDTs in Go.",
		Status:        port.StatusInbox,
		SourceURL:     "",
		SourceNote:    "Author note on consensus algorithms",
		Tags:          []string{"dist-sys", "raft"},
		SourceChannel: "manual",
	})
	if err != nil {
		t.Fatalf("CreateCard: %v", err)
	}

	llmResponse := `[{
		"title": "Decentralized State Machines Analyzed",
		"summary": "Exploring raft-based CRDTs in Go.",
		"tldr": "Raft-based CRDTs merge distributed state safely without write conflicts.",
		"why_care": "Enables strong consistency across multi-region edge nodes.",
		"claims": [
			"CRDTs avoid locking overhead in partition scenarios",
			"Raft ordering guarantees linearizable log replay"
		],
		"open_questions": [
			"What is the network latency penalty across WAN?",
			"How do snapshot truncations behave under high churn?"
		],
		"horizon": "medium-term",
		"signals": {
			"extraction": "full",
			"source_quality": "high"
		},
		"worthiness": {
			"level": "high"
		},
		"references": [
			{"url": "https://raft.github.io", "title": "Raft Consensus"}
		]
	}]`

	llmSrv := llmStub(http.StatusOK, llmResponse)
	defer llmSrv.Close()

	svc := baseSvc(t, st, ch, llmSrv)

	updatedCards, err := svc.Retry(context.Background(), subjectCard.ID)
	if err != nil {
		t.Fatalf("expected Retry to succeed for subject card, got err: %v", err)
	}
	if len(updatedCards) != 1 {
		t.Fatalf("expected 1 updated card, got %d", len(updatedCards))
	}

	updated := updatedCards[0]
	if updated.ID != subjectCard.ID {
		t.Errorf("card ID changed: got %d, want %d", updated.ID, subjectCard.ID)
	}
	if updated.Status != port.StatusInbox {
		t.Errorf("card status = %q, want %q", updated.Status, port.StatusInbox)
	}
	if updated.SourceChannel != "manual" {
		t.Errorf("source channel = %q, want 'manual'", updated.SourceChannel)
	}
	if len(updated.Tags) != 2 || updated.Tags[0] != "dist-sys" || updated.Tags[1] != "raft" {
		t.Errorf("tags changed: got %v", updated.Tags)
	}
	if updated.Title != subjectCard.Title {
		t.Errorf("title changed: got %q, want %q", updated.Title, subjectCard.Title)
	}
	if updated.Summary != subjectCard.Summary {
		t.Errorf("summary changed: got %q, want %q", updated.Summary, subjectCard.Summary)
	}

	if updated.TLDR != "Raft-based CRDTs merge distributed state safely without write conflicts." {
		t.Errorf("TLDR = %q", updated.TLDR)
	}
	if updated.WhyCare != "Enables strong consistency across multi-region edge nodes." {
		t.Errorf("WhyCare = %q", updated.WhyCare)
	}
	if len(updated.Claims) != 2 || updated.Claims[0] != "CRDTs avoid locking overhead in partition scenarios" {
		t.Errorf("Claims = %v", updated.Claims)
	}
	if len(updated.OpenQuestions) != 2 || updated.OpenQuestions[0] != "What is the network latency penalty across WAN?" {
		t.Errorf("OpenQuestions = %v", updated.OpenQuestions)
	}
	if updated.Horizon != port.HorizonMediumTerm {
		t.Errorf("Horizon = %q, want %q", updated.Horizon, port.HorizonMediumTerm)
	}
	if len(updated.References) != 1 || updated.References[0].URL != "https://raft.github.io" {
		t.Errorf("References = %v", updated.References)
	}

	storedCard, err := st.GetCard(context.Background(), subjectCard.ID)
	if err != nil {
		t.Fatalf("GetCard: %v", err)
	}
	if storedCard.Status != port.StatusInbox {
		t.Errorf("stored card status = %q, want %q (should not be dismissed)", storedCard.Status, port.StatusInbox)
	}
	if storedCard.TLDR != updated.TLDR {
		t.Errorf("stored card TLDR not updated: %q", storedCard.TLDR)
	}
}

func TestRetrySubjectCardAllEmptyErrors(t *testing.T) {
	st := newStubStore()
	ch := &stubChannel{}

	emptyCard, err := st.CreateCard(context.Background(), port.Card{
		Title:      "",
		Summary:    "",
		SourceURL:  "",
		SourceNote: "",
		Status:     port.StatusInbox,
	})
	if err != nil {
		t.Fatalf("CreateCard: %v", err)
	}

	llmSrv := llmStub(http.StatusOK, `[]`)
	defer llmSrv.Close()

	svc := baseSvc(t, st, ch, llmSrv)

	_, err = svc.Retry(context.Background(), emptyCard.ID)
	if !errors.Is(err, ErrNothingToReanalyze) {
		t.Fatalf("expected ErrNothingToReanalyze, got: %v", err)
	}
}

func TestCaptureShare_NoiseGateDiscardedCreatesZeroCards(t *testing.T) {
	st := newStubStore()
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"choices":[{"message":{"content":%s}}]}`, strconv.Quote(`{
			"discarded": true,
			"discard_reason": "filtered by noise gate: engagement bait or promotional hype with zero technical substance",
			"cards": []
		}`))
	}))
	defer llm.Close()

	svc := baseSvc(t, st, &stubChannel{}, llm)
	ids, err := svc.CaptureShare(context.Background(), capture.Share{
		Kind: capture.KindLink,
		URL:  "https://x.com/hype/status/123",
	})

	if !errors.Is(err, ErrNoiseGateDiscarded) {
		t.Fatalf("expected ErrNoiseGateDiscarded, got: %v", err)
	}
	if len(ids) != 0 {
		t.Fatalf("expected 0 card IDs, got: %v", ids)
	}
	if len(st.cards) != 0 {
		t.Fatalf("expected 0 cards stored, got: %d", len(st.cards))
	}
}

func TestPurgeOldUploads(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()

	// 1. Stale file (old mod time)
	stale := filepath.Join(dir, "stale.jpg")
	if err := os.WriteFile(stale, []byte("stale data"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldTime := now.Add(-48 * time.Hour)
	_ = os.Chtimes(stale, oldTime, oldTime)

	// 2. Fresh file
	fresh := filepath.Join(dir, "fresh.jpg")
	if err := os.WriteFile(fresh, []byte("fresh data"), 0o644); err != nil {
		t.Fatal(err)
	}

	svc := &Service{
		UploadDir: dir,
		Config: config.Config{
			UploadMaxAgeDays: 1, // 1 day
			UploadMaxSizeMB:  10,
		},
		Clock: func() time.Time { return now },
		Logf:  t.Logf,
	}

	if err := svc.PurgeOldUploads(context.Background()); err != nil {
		t.Fatalf("PurgeOldUploads error: %v", err)
	}

	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("expected stale file to be pruned")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Errorf("expected fresh file to exist")
	}
}

func TestMultiImageVisionSlideDigest(t *testing.T) {
	spy := &promptSpy{}
	st := newStubStore()
	s := baseSvc(t, st, &stubChannel{}, spy.server(t))
	s.Fetcher = stubFetcher{}
	s.Vision = &fakeVisionMulti{
		digests: map[string]string{
			"slide1.jpg": "First slide architecture overview",
			"slide2.jpg": "Second slide database schema",
		},
	}

	ids, err := s.CaptureShare(context.Background(), capture.Share{
		Kind: capture.KindImage,
		Files: []capture.File{
			{Name: "slide1.jpg", Mime: "image/jpeg", Data: []byte("img1")},
			{Name: "slide2.jpg", Mime: "image/jpeg", Data: []byte("img2")},
		},
	})
	if err != nil {
		t.Fatalf("CaptureShare: %v", err)
	}
	if len(ids) != 1 {
		t.Fatalf("ids = %v, want 1 card", ids)
	}

	prompt := spy.last()
	if !strings.Contains(prompt, "[Slide 1 of 2]: First slide architecture overview") {
		t.Errorf("prompt missing slide 1 digest:\n%s", prompt)
	}
	if !strings.Contains(prompt, "[Slide 2 of 2]: Second slide database schema") {
		t.Errorf("prompt missing slide 2 digest:\n%s", prompt)
	}

	if len(st.captures) != 1 {
		t.Fatalf("captures = %d, want 1", len(st.captures))
	}
	for _, cap := range st.captures {
		if !strings.Contains(cap.ImageDigest, "[Slide 1 of 2]: First slide architecture overview") {
			t.Errorf("stored capture missing slide 1 digest: %s", cap.ImageDigest)
		}
	}
}

func TestKindLinkWithImagesRunsVisionOCR(t *testing.T) {
	spy := &promptSpy{}
	st := newStubStore()
	s := baseSvc(t, st, &stubChannel{}, spy.server(t))
	s.Fetcher = stubFetcher{
		recognize: capture.Recognize,
		mediaMeta: func(sh capture.Share) capture.Fetched {
			return capture.Fetched{
				Kind:  capture.KindLink,
				URL:   sh.URL,
				Title: "Instagram Carousel",
				Files: []capture.File{
					{Name: "slide1.jpg", Mime: "image/jpeg", Data: []byte("slide1")},
					{Name: "slide2.jpg", Mime: "image/jpeg", Data: []byte("slide2")},
				},
			}
		},
	}
	s.Vision = &fakeVisionMulti{
		digests: map[string]string{
			"slide1.jpg": "Slide 1: Hook and title",
			"slide2.jpg": "Slide 2: Go concurrent worker pool pattern",
		},
	}

	ids, err := s.CaptureShare(context.Background(), capture.Share{
		Kind: capture.KindLink,
		URL:  "https://www.instagram.com/p/Cxyz123/",
	})
	if err != nil {
		t.Fatalf("CaptureShare: %v", err)
	}
	if len(ids) != 1 {
		t.Fatalf("ids = %v, want 1 card", ids)
	}

	prompt := spy.last()
	if !strings.Contains(prompt, "[Slide 1 of 2]: Slide 1: Hook and title") {
		t.Errorf("prompt missing slide 1 OCR:\n%s", prompt)
	}
	if !strings.Contains(prompt, "[Slide 2 of 2]: Slide 2: Go concurrent worker pool pattern") {
		t.Errorf("prompt missing slide 2 OCR:\n%s", prompt)
	}
}

func TestCaptureShareReTriageWhenNoCardExists(t *testing.T) {
	spy := &promptSpy{}
	st := newStubStore()
	ch := &stubChannel{}
	s := baseSvc(t, st, ch, spy.server(t))
	s.Fetcher = stubFetcher{
		recognize: capture.Recognize,
		mediaMeta: func(sh capture.Share) capture.Fetched {
			return capture.Fetched{
				Kind:  capture.KindLink,
				URL:   sh.URL,
				Title: "Previously Discarded Reel",
				Text:  "Technical substance in caption",
			}
		},
	}

	targetURL := "https://www.instagram.com/reel/Cxyz999/"
	cap, err := st.CreateCapture(context.Background(), port.Capture{
		Kind:      capture.KindLink,
		SourceURL: targetURL,
		Title:     "Previously Discarded Reel",
	})
	if err != nil {
		t.Fatalf("CreateCapture: %v", err)
	}

	ids, err := s.CaptureShare(context.Background(), capture.Share{
		Kind: capture.KindLink,
		URL:  targetURL,
	})
	if err != nil {
		t.Fatalf("CaptureShare: %v", err)
	}
	if len(ids) != 1 {
		t.Fatalf("ids = %v, want 1 card created", ids)
	}
	for _, n := range ch.notifies {
		if n.Kind == "duplicate" {
			t.Errorf("unexpected duplicate notification sent")
		}
	}
	card, err := st.GetCard(context.Background(), ids[0])
	if err != nil {
		t.Fatalf("GetCard: %v", err)
	}
	if card.CaptureID == nil || *card.CaptureID != cap.ID {
		t.Errorf("card captureID = %v, want %d (reused existing capture)", card.CaptureID, cap.ID)
	}
}

func TestForceCapture(t *testing.T) {
	st := newStubStore()
	s := baseSvc(t, st, &stubChannel{}, nil)

	cap, err := st.CreateCapture(context.Background(), port.Capture{
		Kind:        capture.KindImage,
		SourceURL:   "https://www.instagram.com/p/Cxyz777/",
		Title:       "Instagram Tech Carousel",
		Description: "Detailed step-by-step tutorial on distributed systems",
		ImageDigest: "[Slide 1 of 2]: Slide 1\n\n[Slide 2 of 2]: Slide 2",
	})
	if err != nil {
		t.Fatalf("CreateCapture: %v", err)
	}

	card, err := s.ForceCapture(context.Background(), cap.ID)
	if err != nil {
		t.Fatalf("ForceCapture: %v", err)
	}
	if card == nil {
		t.Fatalf("expected non-nil card")
	}
	if card.Title != "Instagram Tech Carousel" {
		t.Errorf("card title = %q, want 'Instagram Tech Carousel'", card.Title)
	}
	if card.Status != port.StatusInbox {
		t.Errorf("card status = %q, want %q", card.Status, port.StatusInbox)
	}
	if card.CaptureID == nil || *card.CaptureID != cap.ID {
		t.Errorf("card captureID = %v, want %d", card.CaptureID, cap.ID)
	}

	card2, err := s.ForceCapture(context.Background(), cap.ID)
	if err != nil {
		t.Fatalf("ForceCapture second call: %v", err)
	}
	if card2.ID != card.ID {
		t.Errorf("second call created new card %d, want existing card %d", card2.ID, card.ID)
	}
}

func TestAutoExportSettings(t *testing.T) {
	st := newStubStore()
	s := baseSvc(t, st, &stubChannel{}, nil)

	ctx := context.Background()
	_ = st.SetSetting(ctx, "obsidian_auto_export", "true")
	_ = st.SetSetting(ctx, "notion_auto_export", "true")
	_ = st.SetSetting(ctx, "joplin_auto_export", "true")

	s.loadAutoExportSettings(ctx)
	if !s.autoExportObsidian || !s.autoExportNotion || !s.autoExportJoplin {
		t.Fatalf("expected all auto-export settings true, got obs=%v notion=%v joplin=%v",
			s.autoExportObsidian, s.autoExportNotion, s.autoExportJoplin)
	}

	// Toggle to false
	_ = st.SetSetting(ctx, "obsidian_auto_export", "false")
	_ = st.SetSetting(ctx, "notion_auto_export", "false")
	_ = st.SetSetting(ctx, "joplin_auto_export", "false")

	s.loadAutoExportSettings(ctx)
	if s.autoExportObsidian || s.autoExportNotion || s.autoExportJoplin {
		t.Fatalf("expected all auto-export settings false, got obs=%v notion=%v joplin=%v",
			s.autoExportObsidian, s.autoExportNotion, s.autoExportJoplin)
	}
}

func TestAutoExport(t *testing.T) {
	st := newStubStore()
	s := baseSvc(t, st, &stubChannel{}, nil)

	ctx := context.Background()
	vaultDir := t.TempDir()
	_ = st.SetSetting(ctx, "obsidian_auto_export", "true")
	_ = st.SetSetting(ctx, "obsidian_vault_path", vaultDir)

	card, err := st.CreateCard(ctx, port.Card{
		Title:  "Test Auto Export",
		Status: port.StatusInbox,
	})
	if err != nil {
		t.Fatalf("CreateCard: %v", err)
	}

	s.loadAutoExportSettings(ctx)
	s.autoExportCard(ctx, card.ID)

	s.WG.Wait()

	entries, err := os.ReadDir(vaultDir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) == 0 {
		t.Fatalf("expected exported markdown file in vaultDir, found 0 files")
	}
}

func TestConcurrentCaptureShare(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "concurrent.db")
	st, err := store.New(dbPath)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	defer st.Close()

	llm := llmStub(http.StatusOK, `[{"title":"Concurrent Article","summary":"test","horizon":"short-term","tags":["tech"],"links":[]}]`)
	defer llm.Close()

	ch := &stubChannel{}
	s := baseSvc(t, st, ch, llm)
	s.Fetcher = textFetcher()

	url := "https://example.com/item-1"
	const concurrency = 10
	var wg sync.WaitGroup
	errCh := make(chan error, concurrency)

	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, err := s.CaptureShare(context.Background(), capture.Share{
				URL:     url,
				Caption: fmt.Sprintf("Caption from user %d", idx),
			})
			if err != nil {
				errCh <- err
			}
		}(i)
	}
	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatalf("unexpected CaptureShare error: %v", err)
	}

	cards, err := st.ListCards(context.Background(), port.CardFilter{Limit: 100})
	if err != nil {
		t.Fatalf("ListCards: %v", err)
	}
	if len(cards) != 1 {
		t.Fatalf("expected exactly 1 card created, got %d", len(cards))
	}
	if cards[0].Title != "Concurrent Article" {
		t.Errorf("expected card title %q, got %q", "Concurrent Article", cards[0].Title)
	}
}

func TestPanicRecovery(t *testing.T) {
	t.Run("GoResearch_CatchesPanicAndFailsTask", func(t *testing.T) {
		st := newStubStore()
		ch := &stubChannel{}
		s := baseSvc(t, st, ch, nil)

		s.Runner = &research.Runner{
			Fetcher: stubFetcher{
				fetchWithCtx: func(ctx context.Context, share capture.Share) capture.Fetched {
					panic("simulated panic in research worker")
				},
			},
		}

		ctx := context.Background()
		card, err := st.CreateCard(ctx, port.Card{
			Title:      "Panic Test Card",
			References: []port.Reference{{URL: "https://example.com/panic-ref"}},
		})
		if err != nil {
			t.Fatalf("CreateCard: %v", err)
		}

		s.GoResearch(ctx, card.ID)
		s.WG.Wait()

		history, err := st.ListResearchByCard(ctx, card.ID)
		if err != nil {
			t.Fatalf("ListResearchByCard: %v", err)
		}
		if len(history) == 0 {
			t.Fatalf("expected research record created")
		}
		res := history[0]
		if res.Status != "failed" {
			t.Errorf("research status = %q, want 'failed'", res.Status)
		}
		if !strings.Contains(res.Error, "panic") {
			t.Errorf("research error = %q, want containing 'panic'", res.Error)
		}

		updatedCard, err := st.GetCard(ctx, card.ID)
		if err != nil {
			t.Fatalf("GetCard: %v", err)
		}
		if updatedCard.ResearchState != port.ResearchStateFailed {
			t.Errorf("card research_state = %q, want %q", updatedCard.ResearchState, port.ResearchStateFailed)
		}
	})

	t.Run("ProcessNextQueued_CatchesPanicAndFailsTask", func(t *testing.T) {
		st := newStubStore()
		ch := &stubChannel{}
		s := baseSvc(t, st, ch, nil)

		s.Runner = &research.Runner{
			Fetcher: stubFetcher{
				fetchWithCtx: func(ctx context.Context, share capture.Share) capture.Fetched {
					panic("simulated panic in queued worker")
				},
			},
		}

		ctx := context.Background()
		card, err := st.CreateCard(ctx, port.Card{
			Title:      "Queued Panic Card",
			References: []port.Reference{{URL: "https://example.com/panic-ref"}},
		})
		if err != nil {
			t.Fatalf("CreateCard: %v", err)
		}

		now := time.Now()
		queued, err := st.BatchQueueResearch(ctx, []int64{card.ID}, nil, &now, "b1")
		if err != nil || len(queued) == 0 {
			t.Fatalf("BatchQueueResearch: %v", err)
		}

		processed, err := s.ProcessNextQueued(ctx, now)
		if !processed {
			t.Errorf("expected ProcessNextQueued to return processed=true")
		}
		if err == nil || !strings.Contains(err.Error(), "panic") {
			t.Errorf("expected panic error returned, got %v", err)
		}

		res, err := st.GetResearch(ctx, queued[0].ID)
		if err != nil {
			t.Fatalf("GetResearch: %v", err)
		}
		if res.Status != "failed" {
			t.Errorf("research status = %q, want 'failed'", res.Status)
		}
		if !strings.Contains(res.Error, "panic") {
			t.Errorf("research error = %q, want containing 'panic'", res.Error)
		}

		updatedCard, err := st.GetCard(ctx, card.ID)
		if err != nil {
			t.Fatalf("GetCard: %v", err)
		}
		if updatedCard.ResearchState != port.ResearchStateFailed {
			t.Errorf("card research_state = %q, want %q", updatedCard.ResearchState, port.ResearchStateFailed)
		}
	})
}

func TestReanalyzeCardNonDestructive(t *testing.T) {
	llm := llmStub(http.StatusOK, `[{
		"title": "Fresh AI Title",
		"summary": "Fresh AI Summary",
		"tldr": "Fresh AI TLDR",
		"why_care": "Fresh AI WhyCare",
		"claims": ["Fresh Claim 1"],
		"open_questions": ["Fresh Question 1"],
		"horizon": "medium-term",
		"tags": ["ai-tag"],
		"proposed_actions": ["Fresh Action 1"],
		"signals": {
			"extraction": "full",
			"source_quality": "primary"
		},
		"worthiness": {
			"level": "high",
			"reason": "Top tier"
		},
		"references": [
			{"kind": "tool", "label": "Go", "url": "https://golang.org"}
		]
	}]`)
	defer llm.Close()

	ctx := context.Background()
	st := newStubStore()
	capID := int64(45)
	st.captures[capID] = port.Capture{ID: capID, Title: "Cap Title", Text: "Cap text body"}

	card := port.Card{
		ID:                 100,
		CaptureID:          &capID,
		Title:              "Old Title",
		Summary:            "Old Summary",
		TLDR:               "Old TLDR",
		WhyCare:            "Old WhyCare",
		Horizon:            "short-term",
		Status:             "doing",
		Tags:               []string{"user-manual-tag"},
		CompletedActions:   []string{"Completed Action 1"},
		ProposedActions:    []string{"Old Action 1"},
		ActionsSource:      "user",
		ResearchVerdict:    "pursue",
		ResearchConfidence: "high",
		ResearchState:      "done",
		Comments:           []port.CardComment{{ID: 1, CardID: 100, Content: "Existing user comment"}},
	}
	st.cards[100] = card

	ch := &stubChannel{}
	svc := baseSvc(t, st, ch, llm)

	updated, err := svc.ReanalyzeCard(ctx, 100)
	if err != nil {
		t.Fatalf("ReanalyzeCard: %v", err)
	}

	// Synthesized fields
	if updated.Title != "Fresh AI Title" {
		t.Errorf("Title = %q, want 'Fresh AI Title'", updated.Title)
	}
	if updated.Summary != "Fresh AI Summary" {
		t.Errorf("Summary = %q, want 'Fresh AI Summary'", updated.Summary)
	}
	if updated.TLDR != "Fresh AI TLDR" {
		t.Errorf("TLDR = %q, want 'Fresh AI TLDR'", updated.TLDR)
	}
	if updated.WhyCare != "Fresh AI WhyCare" {
		t.Errorf("WhyCare = %q, want 'Fresh AI WhyCare'", updated.WhyCare)
	}
	if len(updated.Claims) != 1 || updated.Claims[0] != "Fresh Claim 1" {
		t.Errorf("Claims = %v", updated.Claims)
	}
	if updated.SuggestedHorizon != "medium-term" {
		t.Errorf("SuggestedHorizon = %q, want 'medium-term'", updated.SuggestedHorizon)
	}
	if len(updated.SuggestedTags) != 1 || updated.SuggestedTags[0] != "ai-tag" {
		t.Errorf("SuggestedTags = %v", updated.SuggestedTags)
	}
	if len(updated.ProposedActions) != 1 || updated.ProposedActions[0] != "Fresh Action 1" {
		t.Errorf("ProposedActions = %v", updated.ProposedActions)
	}
	if updated.ActionsSource != "triage" {
		t.Errorf("ActionsSource = %q, want 'triage'", updated.ActionsSource)
	}

	// Preserved user state
	if updated.Status != "doing" {
		t.Errorf("Status = %q, want preserved 'doing'", updated.Status)
	}
	if updated.Horizon != "short-term" {
		t.Errorf("Horizon = %q, want preserved 'short-term'", updated.Horizon)
	}
	if len(updated.Tags) != 1 || updated.Tags[0] != "user-manual-tag" {
		t.Errorf("Tags = %v, want preserved ['user-manual-tag']", updated.Tags)
	}
	if len(updated.CompletedActions) != 1 || updated.CompletedActions[0] != "Completed Action 1" {
		t.Errorf("CompletedActions = %v, want preserved ['Completed Action 1']", updated.CompletedActions)
	}
	if updated.ResearchVerdict != "pursue" || updated.ResearchConfidence != "high" || updated.ResearchState != "done" {
		t.Errorf("Research fields changed: verdict=%q conf=%q state=%q", updated.ResearchVerdict, updated.ResearchConfidence, updated.ResearchState)
	}
	if len(updated.Comments) != 1 || updated.Comments[0].Content != "Existing user comment" {
		t.Errorf("Comments changed: %v", updated.Comments)
	}
}

func TestReanalyzeCardSubjectCardFallback(t *testing.T) {
	var capturedBody string
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		capturedBody = string(b)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"choices":[{"message":{"content":%s}}]}`, strconv.Quote(`[{
			"title": "Synthesized Subject Title",
			"summary": "Synthesized Subject Summary",
			"tldr": "Synthesized Subject TLDR",
			"why_care": "Synthesized Subject WhyCare",
			"claims": ["Claim from note"],
			"open_questions": ["Question from note"],
			"horizon": "short-term",
			"tags": ["ai-subject-tag"],
			"proposed_actions": ["Action 1"],
			"signals": {
				"extraction": "full",
				"source_quality": "primary"
			},
			"worthiness": {
				"level": "medium",
				"reason": "Note based"
			}
		}]`))
	}))
	defer llm.Close()

	ctx := context.Background()
	st := newStubStore()

	// Subject card: CaptureID is nil, Summary is empty, context reconstructed from Title and SourceNote
	card := port.Card{
		ID:                 200,
		CaptureID:          nil,
		Title:              "User Subject Title",
		Summary:            "",
		SourceNote:         "Detailed manual note describing the subject context.",
		SourceURL:          "",
		TLDR:               "Old TLDR",
		WhyCare:            "Old WhyCare",
		Horizon:            "long-term",
		Status:             "inbox",
		Tags:               []string{"user-tag"},
		CompletedActions:   []string{"Done Action"},
		ProposedActions:    []string{"Old Proposed Action"},
		ActionsSource:      "user",
		ResearchVerdict:    "defer",
		ResearchConfidence: "medium",
		ResearchState:      "queued",
		Comments:           []port.CardComment{{ID: 2, CardID: 200, Content: "Keep this comment"}},
	}
	st.cards[200] = card

	ch := &stubChannel{}
	svc := baseSvc(t, st, ch, llm)

	updated, err := svc.ReanalyzeCard(ctx, 200)
	if err != nil {
		t.Fatalf("ReanalyzeCard: %v", err)
	}

	// Verify fallback context was sent to LLM from Title and SourceNote (as fallback Text)
	if !strings.Contains(capturedBody, "User Subject Title") {
		t.Errorf("expected LLM prompt to contain card Title, got: %s", capturedBody)
	}
	if !strings.Contains(capturedBody, "Detailed manual note describing the subject context.") {
		t.Errorf("expected LLM prompt to contain card SourceNote, got: %s", capturedBody)
	}

	// Verify synthesized fields updated
	if updated.Title != "Synthesized Subject Title" {
		t.Errorf("Title = %q, want 'Synthesized Subject Title'", updated.Title)
	}
	if updated.Summary != "Synthesized Subject Summary" {
		t.Errorf("Summary = %q, want 'Synthesized Subject Summary'", updated.Summary)
	}
	if updated.TLDR != "Synthesized Subject TLDR" {
		t.Errorf("TLDR = %q, want 'Synthesized Subject TLDR'", updated.TLDR)
	}
	if updated.WhyCare != "Synthesized Subject WhyCare" {
		t.Errorf("WhyCare = %q, want 'Synthesized Subject WhyCare'", updated.WhyCare)
	}
	if len(updated.Claims) != 1 || updated.Claims[0] != "Claim from note" {
		t.Errorf("Claims = %v", updated.Claims)
	}

	// Verify user-owned fields preserved
	if updated.CaptureID != nil {
		t.Errorf("CaptureID = %v, want nil", updated.CaptureID)
	}
	if updated.SourceNote != "Detailed manual note describing the subject context." {
		t.Errorf("SourceNote = %q, want preserved", updated.SourceNote)
	}
	if updated.Status != "inbox" {
		t.Errorf("Status = %q, want 'inbox'", updated.Status)
	}
	if updated.Horizon != "long-term" {
		t.Errorf("Horizon = %q, want 'long-term'", updated.Horizon)
	}
	if len(updated.Tags) != 1 || updated.Tags[0] != "user-tag" {
		t.Errorf("Tags = %v, want ['user-tag']", updated.Tags)
	}
	if len(updated.CompletedActions) != 1 || updated.CompletedActions[0] != "Done Action" {
		t.Errorf("CompletedActions = %v, want ['Done Action']", updated.CompletedActions)
	}
	if updated.ResearchVerdict != "defer" || updated.ResearchConfidence != "medium" || updated.ResearchState != "queued" {
		t.Errorf("Research fields changed: verdict=%q conf=%q state=%q", updated.ResearchVerdict, updated.ResearchConfidence, updated.ResearchState)
	}
	if len(updated.Comments) != 1 || updated.Comments[0].Content != "Keep this comment" {
		t.Errorf("Comments changed: %v", updated.Comments)
	}
}

func TestRetryRebuildPreservesCoverImage(t *testing.T) {
	analysis := `[{"title":"Retried","summary":"Rebuilt card","horizon":"short-term","tags":[],"links":[]}] `
	cases := []struct {
		name      string
		capCover  string
		cardCover string
		wantCover string
	}{
		{name: "from capture", capCover: "https://cdn.example.com/cap.jpg", cardCover: "", wantCover: "https://cdn.example.com/cap.jpg"},
		{name: "card cover wins over capture when capture empty", capCover: "", cardCover: "https://cdn.example.com/edited.jpg", wantCover: "https://cdn.example.com/edited.jpg"},
		{name: "capture cover used when present", capCover: "https://cdn.example.com/cap.jpg", cardCover: "https://cdn.example.com/edited.jpg", wantCover: "https://cdn.example.com/cap.jpg"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := newStubStore()
			ctx := context.Background()
			pageURL := "https://example.com/cover-retry"
			cap, err := st.CreateCapture(ctx, port.Capture{
				Kind:       "link",
				SourceURL:  pageURL,
				Title:      "Cover retry",
				Text:       "Stored article text long enough to be usable for retry analysis of this card.",
				CoverImage: tc.capCover,
			})
			if err != nil {
				t.Fatalf("CreateCapture: %v", err)
			}
			failed, err := st.CreateCard(ctx, port.Card{
				CaptureID:      &cap.ID,
				Title:          "Analysis failed",
				Summary:        "Analysis failed, see source.",
				Status:         port.StatusInbox,
				SourceURL:      pageURL,
				SourceNote:     pageURL,
				CoverImage:     tc.cardCover,
				AnalysisFailed: true,
			})
			if err != nil {
				t.Fatalf("CreateCard: %v", err)
			}
			llmSrv := llmStub(http.StatusOK, analysis)
			defer llmSrv.Close()
			s := baseSvc(t, st, &stubChannel{}, llmSrv)

			cards, err := s.Retry(ctx, failed.ID)
			if err != nil {
				t.Fatalf("Retry: %v", err)
			}
			if len(cards) != 1 {
				t.Fatalf("Retry created %d cards, want 1", len(cards))
			}
			if cards[0].ID == failed.ID {
				t.Fatalf("expected non-in-place rebuild, got original card %d", failed.ID)
			}
			if cards[0].CoverImage != tc.wantCover {
				t.Fatalf("CoverImage = %q, want %q", cards[0].CoverImage, tc.wantCover)
			}
		})
	}
}

func TestForceCapturePreservesCoverImage(t *testing.T) {
	st := newStubStore()
	s := baseSvc(t, st, &stubChannel{}, nil)
	cap, err := st.CreateCapture(context.Background(), port.Capture{
		Kind:       capture.KindLink,
		SourceURL:  "https://example.com/force-cover",
		Title:      "Force cover",
		Text:       "Body",
		CoverImage: "https://cdn.example.com/force.jpg",
	})
	if err != nil {
		t.Fatalf("CreateCapture: %v", err)
	}
	card, err := s.ForceCapture(context.Background(), cap.ID)
	if err != nil {
		t.Fatalf("ForceCapture: %v", err)
	}
	if card.CoverImage != "https://cdn.example.com/force.jpg" {
		t.Fatalf("CoverImage = %q, want https://cdn.example.com/force.jpg", card.CoverImage)
	}
}
