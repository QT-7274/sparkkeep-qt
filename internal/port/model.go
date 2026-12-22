package port

import (
	"encoding/json"
	"strings"
	"time"
	"unicode"
)

const (
	HorizonShortTerm  = "short-term"
	HorizonMediumTerm = "medium-term"
	HorizonLongTerm   = "long-term"

	StatusInbox       = "inbox"
	StatusResearching = "researching"
	StatusReview      = "review"
	StatusToDo        = "to-do"
	StatusInProgress  = "in-progress"
	StatusDone        = "done"
	StatusShelved     = "shelved"
	StatusDismissed   = "dismissed"

	RefKindURL         = "url"
	RefKindRepo        = "repo"
	RefKindTool        = "tool"
	RefKindProduct     = "product"
	RefKindPerson      = "person"
	RefKindOrg         = "org"
	RefKindPaper       = "paper"
	RefKindOther       = "other"
	CardTypeTool       = "tool"
	CardTypeRepo       = "repo"
	CardTypeArticle    = "article"
	CardTypeIdea       = "idea"
	CardTypeClaim      = "claim"
	CardTypeTutorial   = "tutorial"
	CardTypeProduct    = "product"
	CardTypeCompany    = "company"
	CardTypePaper      = "paper"
	CardTypeVideo      = "video"
	CardTypeBook       = "book"
	CardTypeGuide      = "guide"
	CardTypePlace      = "place"
	CardTypeQuote      = "quote"
	CardTypeCollection = "collection"
	CardTypeOther      = "other"

	DefaultInterfaceLocale = "en"
)

var AllCanonicalCardTypes = []string{
	CardTypeArticle,
	CardTypeVideo,
	CardTypeBook,
	CardTypeGuide,
	CardTypeProduct,
	CardTypePlace,
	CardTypeIdea,
	CardTypeQuote,
	CardTypeTool,
	CardTypeRepo,
	CardTypePaper,
	CardTypeCompany,
	CardTypeClaim,
	CardTypeTutorial,
	CardTypeCollection,
}

var canonicalTypeAliases = map[string]string{
	// article
	"article": CardTypeArticle, "articol": CardTypeArticle, "articulo": CardTypeArticle, "artigo": CardTypeArticle, "artikel": CardTypeArticle,
	// video
	"video": CardTypeVideo,
	// book
	"book": CardTypeBook, "carte": CardTypeBook, "libro": CardTypeBook, "livro": CardTypeBook, "livre": CardTypeBook, "buch": CardTypeBook,
	// guide
	"guide": CardTypeGuide, "ghid": CardTypeGuide, "guia": CardTypeGuide, "leitfaden": CardTypeGuide,
	// product
	"product": CardTypeProduct, "produs": CardTypeProduct, "producto": CardTypeProduct, "produto": CardTypeProduct, "produit": CardTypeProduct, "produkt": CardTypeProduct,
	// place
	"place": CardTypePlace, "loc": CardTypePlace, "lugar": CardTypePlace, "lieu": CardTypePlace, "ort": CardTypePlace,
	// idea
	"idea": CardTypeIdea, "idee": CardTypeIdea, "ideia": CardTypeIdea,
	// quote
	"quote": CardTypeQuote, "citat": CardTypeQuote, "cita": CardTypeQuote, "citacao": CardTypeQuote, "citation": CardTypeQuote, "zitat": CardTypeQuote,
	// tool
	"tool": CardTypeTool, "tools": CardTypeTool, "instrument": CardTypeTool, "herramienta": CardTypeTool, "ferramenta": CardTypeTool, "outil": CardTypeTool, "werkzeug": CardTypeTool,
	// repo
	"repo": CardTypeRepo, "repository": CardTypeRepo, "depozit": CardTypeRepo, "repositorio": CardTypeRepo, "depot": CardTypeRepo,
	// paper
	"paper": CardTypePaper, "lucrare": CardTypePaper, "articulo cientifico": CardTypePaper, "artigo cientifico": CardTypePaper, "publication": CardTypePaper, "facharbeit": CardTypePaper,
	// company
	"company": CardTypeCompany, "companie": CardTypeCompany, "empresa": CardTypeCompany, "entreprise": CardTypeCompany, "unternehmen": CardTypeCompany,
	// claim
	"claim": CardTypeClaim, "afirmatie": CardTypeClaim, "afirmacion": CardTypeClaim, "afirmacao": CardTypeClaim, "behauptung": CardTypeClaim,
	// tutorial
	"tutorial": CardTypeTutorial, "tutoriel": CardTypeTutorial,
	// collection
	"collection": CardTypeCollection, "colectie": CardTypeCollection, "coleccion": CardTypeCollection, "colecao": CardTypeCollection, "sammlung": CardTypeCollection,
	// other
	"other": CardTypeOther, "altul": CardTypeOther, "otro": CardTypeOther, "outro": CardTypeOther, "autre": CardTypeOther, "sonstiges": CardTypeOther,
}

func stripDiacritics(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch r {
		case 'á', 'à', 'ä', 'â', 'ã', 'å', 'ā':
			b.WriteRune('a')
		case 'é', 'è', 'ë', 'ê', 'ē':
			b.WriteRune('e')
		case 'í', 'ì', 'ï', 'î', 'ī':
			b.WriteRune('i')
		case 'ó', 'ò', 'ö', 'ô', 'õ', 'ō':
			b.WriteRune('o')
		case 'ú', 'ù', 'ü', 'û', 'ū':
			b.WriteRune('u')
		case 'ç':
			b.WriteRune('c')
		case 'ñ':
			b.WriteRune('n')
		case 'ș', 'ş':
			b.WriteRune('s')
		case 'ț', 'ţ':
			b.WriteRune('t')
		case 'ă':
			b.WriteRune('a')
		default:
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == ' ' {
				b.WriteRune(unicode.ToLower(r))
			}
		}
	}
	return strings.TrimSpace(b.String())
}

func ResolveCardType(raw string) string {
	cleaned := stripDiacritics(raw)
	if slug, ok := canonicalTypeAliases[cleaned]; ok {
		return slug
	}
	return strings.ToLower(strings.TrimSpace(raw))
}

var SupportedLocales = []string{"en", "ro", "es", "pt-BR", "fr", "de", "zh"}

func IsValidInterfaceLocale(loc string) bool {
	for _, s := range SupportedLocales {
		if s == loc {
			return true
		}
	}
	return false
}

func LocaleToLanguageName(loc string) string {
	switch loc {
	case "ro":
		return "Romanian"
	case "es":
		return "Spanish"
	case "pt-BR":
		return "Portuguese"
	case "fr":
		return "French"
	case "de":
		return "German"
	case "zh":
		return "Chinese"
	default:
		return "English"
	}
}

func ResolveLocale(langOrLoc string) string {
	s := strings.ToLower(strings.TrimSpace(langOrLoc))
	if s == "" {
		return "en"
	}
	for _, loc := range SupportedLocales {
		if strings.EqualFold(loc, s) {
			return loc
		}
	}
	switch {
	case strings.HasPrefix(s, "ro") || strings.Contains(s, "roman") || strings.Contains(s, "român"):
		return "ro"
	case strings.HasPrefix(s, "es") || strings.Contains(s, "span") || strings.Contains(s, "españ") || strings.Contains(s, "espan"):
		return "es"
	case strings.HasPrefix(s, "pt") || strings.Contains(s, "portug"):
		return "pt-BR"
	case strings.HasPrefix(s, "fr") || strings.Contains(s, "french") || strings.Contains(s, "franç") || strings.Contains(s, "franc"):
		return "fr"
	case strings.HasPrefix(s, "de") || strings.Contains(s, "german") || strings.Contains(s, "deutsch"):
		return "de"
	case strings.HasPrefix(s, "zh") || strings.Contains(s, "chinese") || strings.Contains(s, "中文") || strings.Contains(s, "汉语"):
		return "zh"
	default:
		return "en"
	}
}

func ResolveRecommendation(raw string) string {
	cleaned := stripDiacritics(raw)
	switch cleaned {
	case "pursue", "poursuivre", "perseguir", "weiterverfolgen", "urmareste", "seguir":
		return "pursue"
	case "skip", "passer", "ignorar", "uberspringen", "ueberspringen", "omite", "sari":
		return "skip"
	case "watch", "surveiller", "observar", "beobachten", "vormerken", "monitorizeaza", "monitor":
		return "watch"
	default:
		return "watch"
	}
}

func ResolveConfidence(raw string) string {
	cleaned := stripDiacritics(raw)
	switch cleaned {
	case "high", "hoch", "haute", "alta", "ridicata":
		return "high"
	case "medium", "mittel", "moyenne", "media", "medie":
		return "medium"
	case "low", "niedrig", "faible", "baja", "scazuta":
		return "low"
	default:
		return "medium"
	}
}

func ResolveClaimStatus(raw string) string {
	cleaned := stripDiacritics(raw)
	switch cleaned {
	case "supported", "unterstutzt", "unterstuetzt", "soutenu", "apoyado", "suportado", "sustinut":
		return "supported"
	case "disputed", "umstritten", "conteste", "disputado", "contestat":
		return "disputed"
	case "unverified", "unbestatigt", "unbestaetigt", "non verifie", "no verificado", "nao verificado", "neconfirmat", "neverificat":
		return "unverified"
	default:
		return "unverified"
	}
}

func ResolveReferenceKind(k string) string {
	raw := stripDiacritics(k)
	switch raw {
	case "url", "link", "legatura", "enlace", "lien":
		return RefKindURL
	case "repo", "repository", "depozit", "repositorio", "depot":
		return RefKindRepo
	case "tool", "tools", "instrument", "herramienta", "ferramenta", "outil", "werkzeug":
		return RefKindTool
	case "product", "produs", "producto", "produto", "produit", "produkt":
		return RefKindProduct
	case "person", "persoana", "persona", "personne":
		return RefKindPerson
	case "org", "organization", "organisation", "organizatie", "organizacion", "unternehmung":
		return RefKindOrg
	case "paper", "lucrare", "articulo cientifico", "publication", "facharbeit":
		return RefKindPaper
	default:
		if ValidReferenceKind(strings.ToLower(strings.TrimSpace(k))) {
			return strings.ToLower(strings.TrimSpace(k))
		}
		return RefKindOther
	}
}

var DefaultCardTypes = []string{
	CardTypeArticle,
	CardTypeVideo,
	CardTypeBook,
	CardTypeGuide,
	CardTypeProduct,
	CardTypePlace,
	CardTypeIdea,
	CardTypeQuote,
}

const (
	ResearchStateNone    = "none"
	ResearchStateQueued  = "queued"
	ResearchStateRunning = "running"
	ResearchStateDone    = "done"
	ResearchStateFailed  = "failed"
)

func ValidHorizon(h string) bool {
	return h == HorizonShortTerm || h == HorizonMediumTerm || h == HorizonLongTerm
}

func NormalizeHorizon(raw string) string {
	cleaned := stripDiacritics(raw)
	cleaned = strings.ReplaceAll(cleaned, "_", " ")
	cleaned = strings.ReplaceAll(cleaned, "-", " ")
	cleaned = strings.Join(strings.Fields(cleaned), " ")

	switch cleaned {
	case "short term", "shortterm", "short", "now", "soon", "immediate",
		"termen scurt", "corto plazo", "curto prazo", "court terme", "kurzfristig":
		return HorizonShortTerm
	case "medium term", "mediumterm", "medium",
		"termen mediu", "medio plazo", "medio", "moyen terme", "mittelfristig":
		return HorizonMediumTerm
	case "long term", "longterm", "long",
		"termen lung", "largo plazo", "longo prazo", "long terme", "langfristig",
		"lifetime", "life time", "bucket", "bucket list", "bucketlist", "someday":
		return HorizonLongTerm
	default:
		return HorizonShortTerm
	}
}

func ValidStatus(s string) bool {
	return s == StatusInbox || s == StatusReview || s == StatusToDo || s == StatusInProgress || s == StatusDone || s == StatusShelved || s == StatusDismissed
}

func ValidResearchState(s string) bool {
	return s == ResearchStateNone || s == ResearchStateQueued || s == ResearchStateRunning || s == ResearchStateDone || s == ResearchStateFailed
}

func ValidReferenceKind(k string) bool {
	switch k {
	case RefKindURL, RefKindRepo, RefKindTool, RefKindProduct, RefKindPerson, RefKindOrg, RefKindPaper, RefKindOther:
		return true
	default:
		return false
	}
}

type Reference struct {
	Kind  string `json:"kind"`
	Label string `json:"label"`
	URL   string `json:"url,omitempty"`
}

type Signals struct {
	Extraction    string `json:"extraction"`
	Promo         bool   `json:"promo"`
	SourceQuality string `json:"source_quality"`
	PublishedAt   string `json:"published_at,omitempty"`
}

type Worthiness struct {
	Level  string `json:"level"`
	Reason string `json:"reason"`
}

type Provenance struct {
	Channel string `json:"source_channel,omitempty"`
	ChatID  string `json:"source_channel_chat_id,omitempty"`
	MsgID   string `json:"source_channel_msg_id,omitempty"`
}

type Card struct {
	ID                 int64       `json:"id"`
	CaptureID          *int64      `json:"capture_id,omitempty"`
	Title              string      `json:"title"`
	Summary            string      `json:"summary"`
	Horizon            string      `json:"horizon"`
	Status             string      `json:"status"`
	SourceURL          string      `json:"source_url"`
	SourceNote         string      `json:"source_note"`
	CoverImage         string      `json:"cover_image"`
	Tags               []string    `json:"tags"`
	References         []Reference `json:"references"`
	Type               string      `json:"type"`
	TLDR               string      `json:"tldr"`
	WhyCare            string      `json:"why_care"`
	Claims             []string    `json:"claims"`
	OpenQuestions      []string    `json:"open_questions"`
	Signals            Signals     `json:"signals"`
	Worthiness         Worthiness  `json:"worthiness"`
	ExecutiveSummary   string      `json:"executive_summary"`
	ValueProposition   string      `json:"value_proposition"`
	ProposedActions    []string    `json:"proposed_actions"`
	CompletedActions   []string    `json:"completed_actions"` // texts of ProposedActions checked off by the user
	ActionsSource      string      `json:"actions_source"`
	AnalysisFailed     bool        `json:"analysis_failed"`
	ResearchVerdict    string      `json:"research_verdict,omitempty"`
	ResearchConfidence string      `json:"research_confidence,omitempty"`
	SuggestedHorizon   string      `json:"suggested_horizon,omitempty"`
	SuggestedTags      []string    `json:"suggested_tags,omitempty"`
	ResearchState      string      `json:"research_state,omitempty"`
	Provenance
	SourceChannel       string        `json:"source_channel,omitempty"`
	SourceChannelChatID string        `json:"source_channel_chat_id,omitempty"`
	SourceChannelMsgID  string        `json:"source_channel_msg_id,omitempty"`
	CreatedAt           time.Time     `json:"created_at"`
	UpdatedAt           time.Time     `json:"updated_at"`
	Comments            []CardComment `json:"comments,omitempty"`
}

func (c *Card) syncProvenance() {
	if c.SourceChannel == "" {
		c.SourceChannel = c.Provenance.Channel
	}
	if c.Provenance.Channel == "" {
		c.Provenance.Channel = c.SourceChannel
	}
	if c.SourceChannelChatID == "" {
		c.SourceChannelChatID = c.Provenance.ChatID
	}
	if c.Provenance.ChatID == "" {
		c.Provenance.ChatID = c.SourceChannelChatID
	}
	if c.SourceChannelMsgID == "" {
		c.SourceChannelMsgID = c.Provenance.MsgID
	}
	if c.Provenance.MsgID == "" {
		c.Provenance.MsgID = c.SourceChannelMsgID
	}
}

func (c Card) MarshalJSON() ([]byte, error) {
	c.syncProvenance()
	type Alias Card
	return json.Marshal(Alias(c))
}

func (c *Card) UnmarshalJSON(data []byte) error {
	type Alias Card
	var aux Alias
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	*c = Card(aux)
	c.syncProvenance()
	return nil
}

type CardComment struct {
	ID        int64     `json:"id"`
	CardID    int64     `json:"card_id"`
	Content   string    `json:"content"`
	CreatedAt time.Time `json:"created_at"`
}

type Capture struct {
	ID        int64  `json:"id"`
	Kind      string `json:"kind"`
	SourceURL string `json:"source_url"`
	Provenance
	SourceChannel    string    `json:"source_channel,omitempty"`
	Title            string    `json:"title"`
	Description      string    `json:"description"`
	Text             string    `json:"text"`
	Caption          string    `json:"caption"`
	Transcript       string    `json:"transcript"`
	ImageDigest      string    `json:"image_digest"`
	CoverImage       string    `json:"cover_image,omitempty"`
	ArticleHTML      string    `json:"article_html,omitempty"`
	ArticleTruncated bool      `json:"article_truncated,omitempty"`
	NormalizedURL    string    `json:"normalized_url,omitempty"`
	Notes            []string  `json:"notes"`
	CreatedAt        time.Time `json:"created_at"`
}

func (c *Capture) syncProvenance() {
	if c.SourceChannel == "" {
		c.SourceChannel = c.Provenance.Channel
	}
	if c.Provenance.Channel == "" {
		c.Provenance.Channel = c.SourceChannel
	}
}

func (c Capture) MarshalJSON() ([]byte, error) {
	c.syncProvenance()
	type Alias Capture
	return json.Marshal(Alias(c))
}

func (c *Capture) UnmarshalJSON(data []byte) error {
	type Alias Capture
	var aux Alias
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	*c = Capture(aux)
	c.syncProvenance()
	return nil
}

type ResearchStep struct {
	ID         string    `json:"id"`
	Status     string    `json:"status"` // "running", "done", "failed", "skipped"
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	Note       string    `json:"note,omitempty"`
}

type Source struct {
	ID          string    `json:"id"`
	URL         string    `json:"url"`
	Title       string    `json:"title"`
	FetchedAt   time.Time `json:"fetched_at"`
	Origin      string    `json:"origin"` // "capture" | "reference" | "search"
	ClippedText string    `json:"clipped_text"`
	Questions   []string  `json:"questions,omitempty"` // question IDs served by this source (e.g. ["Q1"])
}

type ResearchQuestion struct {
	ID            string   `json:"id"`
	Question      string   `json:"question"`
	Query         string   `json:"query"`
	PreferDomains []string `json:"prefer_domains,omitempty"`
}

type ResearchPlan struct {
	Questions []ResearchQuestion `json:"questions"`
}

const (
	StepKindGround       = "ground"
	StepKindResolveRefs  = "resolve_refs"
	StepKindPlan         = "plan"
	StepKindSearch       = "search"
	StepKindRead         = "read"
	StepKindVerifyClaims = "verify_claims"
	StepKindLandscape    = "landscape"
	StepKindVerdict      = "verdict"
	StepKindReport       = "report"
	StepKindCustom       = "custom"
)

type CustomStepConfig struct {
	Instruction   string   `json:"instruction,omitempty"`
	OutputHeading string   `json:"output_heading,omitempty"`
	Inputs        []string `json:"inputs,omitempty"`      // "capture", "references", "sources", "previous_steps"
	ToolPolicy    string   `json:"tool_policy,omitempty"` // "none", "search"
	Role          string   `json:"role,omitempty"`        // "research_plan", "research_synthesis"
	MaxQueries    int      `json:"max_queries,omitempty"`
	UseProfile    *bool    `json:"use_profile,omitempty"`
}

type UserProfile struct {
	Goals       string   `json:"goals,omitempty"`
	Skills      []string `json:"skills,omitempty"`
	Stack       []string `json:"stack,omitempty"` // matches stack and stack_tools
	Interests   []string `json:"interests,omitempty"`
	Constraints string   `json:"constraints,omitempty"`
	Language    string   `json:"language,omitempty"`
}

func (p *UserProfile) UnmarshalJSON(data []byte) error {
	type Alias UserProfile
	var aux struct {
		Alias
		StackTools []string `json:"stack_tools"`
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	*p = UserProfile(aux.Alias)
	if len(p.Stack) == 0 && len(aux.StackTools) > 0 {
		p.Stack = aux.StackTools
	}
	return nil
}

// TotalChars returns the total count of character content across all profile fields.
func (p *UserProfile) TotalChars() int {
	if p == nil {
		return 0
	}
	n := len(p.Goals) + len(p.Constraints) + len(p.Language)
	for _, s := range p.Skills {
		n += len(s)
	}
	for _, s := range p.Stack {
		n += len(s)
	}
	for _, s := range p.Interests {
		n += len(s)
	}
	return n
}

// IsEmpty returns true if all fields are empty.
func (p *UserProfile) IsEmpty() bool {
	if p == nil {
		return true
	}
	return strings.TrimSpace(p.Goals) == "" &&
		len(p.Skills) == 0 &&
		len(p.Stack) == 0 &&
		len(p.Interests) == 0 &&
		strings.TrimSpace(p.Constraints) == "" &&
		strings.TrimSpace(p.Language) == ""
}

type PlaybookStep struct {
	ID         int64            `json:"id,omitempty"`
	PlaybookID int64            `json:"playbook_id,omitempty"`
	Position   int              `json:"position"`
	Kind       string           `json:"kind"` // ground | resolve_refs | plan | search | read | verify_claims | landscape | verdict | report | custom
	Name       string           `json:"name"`
	Enabled    bool             `json:"enabled"`
	Config     CustomStepConfig `json:"config"`
}

type Playbook struct {
	ID          int64          `json:"id"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	IsBuiltin   bool           `json:"is_builtin"`
	CardTypes   []string       `json:"card_types"`
	Version     int            `json:"version"`
	Steps       []PlaybookStep `json:"steps"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
}

type Research struct {
	ID               int64           `json:"id"`
	CardID           int64           `json:"card_id"`
	Status           string          `json:"status"`
	Query            string          `json:"query"`
	Findings         string          `json:"findings"`
	Error            string          `json:"error,omitempty"`
	Steps            []ResearchStep  `json:"steps"`
	Sources          []Source        `json:"sources"`
	Plan             *ResearchPlan   `json:"plan,omitempty"`
	Result           *ResearchResult `json:"result,omitempty"`
	Tokens           int             `json:"tokens"`
	PlaybookID       *int64          `json:"playbook_id,omitempty"`
	PlaybookSnapshot *Playbook       `json:"playbook_snapshot,omitempty"`
	FeedbackRating   *string         `json:"feedback_rating,omitempty"` // "thumbs_up" | "thumbs_down"
	FeedbackComment  *string         `json:"feedback_comment,omitempty"`
	FeedbackAt       *time.Time      `json:"feedback_at,omitempty"`
	ScheduledFor     *time.Time      `json:"scheduled_for,omitempty"`
	BatchID          *string         `json:"batch_id,omitempty"`
	ShareToken       string          `json:"share_token,omitempty"`
	QueuePosition    int             `json:"queue_position,omitempty"`
	CreatedAt        time.Time       `json:"created_at"`
}

type ResearchRuleFilter struct {
	Status      string   `json:"status,omitempty"`
	Worthiness  string   `json:"worthiness,omitempty"`
	Type        string   `json:"type,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	MaxAgeHours int      `json:"max_age_hours,omitempty"`
}

type ResearchRule struct {
	ID         string             `json:"id"`
	Name       string             `json:"name"`
	Enabled    bool               `json:"enabled"`
	Time       string             `json:"time"` // "HH:MM", e.g. "02:00"
	Filters    ResearchRuleFilter `json:"filters"`
	MaxCards   int                `json:"max_cards"`
	PlaybookID *int64             `json:"playbook_id,omitempty"`
	LastRunAt  *time.Time         `json:"last_run_at,omitempty"`
}

type StepMetric struct {
	Step        string  `json:"step"`
	Runs        int     `json:"runs"`
	Success     int     `json:"success"`
	Failed      int     `json:"failed"`
	SuccessRate float64 `json:"success_rate"`
}

type FeedbackMetrics struct {
	Total         int     `json:"total"`
	ThumbsUp      int     `json:"thumbs_up"`
	ThumbsDown    int     `json:"thumbs_down"`
	ThumbsUpRatio float64 `json:"thumbs_up_ratio"`
}

type PipelineMetrics struct {
	CapturesCount          int             `json:"captures_count"`
	CardsCount             int             `json:"cards_count"`
	TriageByStatus         map[string]int  `json:"triage_by_status"`
	MedianInboxTimeSeconds int64           `json:"median_inbox_time_seconds"`
	ResearchConversionRate float64         `json:"research_conversion_rate"`
	RunsByPlaybook         map[string]int  `json:"runs_by_playbook"`
	StepMetrics            []StepMetric    `json:"step_metrics"`
	Feedback               FeedbackMetrics `json:"feedback"`
	AvgTokens              int             `json:"avg_tokens"`
	AvgTokensByRole        map[string]int  `json:"avg_tokens_by_role"`
}

type ClaimVerdict struct {
	Claim     string   `json:"claim"`
	Status    string   `json:"status"` // supported | disputed | unverified
	Rationale string   `json:"rationale"`
	Sources   []string `json:"sources"`
}

type LandscapeItem struct {
	Name         string   `json:"name"`
	URL          string   `json:"url,omitempty"`
	OneLiner     string   `json:"one_liner"`
	HowItDiffers string   `json:"how_it_differs"`
	Sources      []string `json:"sources"`
}

type ResearchVerdict struct {
	Recommendation   string   `json:"recommendation"` // pursue | watch | skip
	ForWhom          string   `json:"for_whom"`
	Risks            []string `json:"risks"`
	Confidence       string   `json:"confidence"` // high | medium | low
	NextActions      []string `json:"next_actions"`
	SuggestedHorizon string   `json:"suggested_horizon,omitempty"`
	SuggestedTags    []string `json:"suggested_tags,omitempty"`
}

type ResearchResult struct {
	Claims    []ClaimVerdict   `json:"claims"`
	Landscape []LandscapeItem  `json:"landscape"`
	Verdict   *ResearchVerdict `json:"verdict,omitempty"`
}

type Tag struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type CardFilter struct {
	Horizon string
	Status  string
	Tag     string
	Query   string
	Since   time.Time
	Limit   int
	Offset  int
	// StaleDays > 0 keeps only cards untouched for at least that many days.
	StaleDays int
}

type CardPatch struct {
	Title               *string
	Summary             *string
	Status              *string
	Horizon             *string
	Note                *string
	ExecutiveSummary    *string
	ValueProposition    *string
	ProposedActions     *[]string
	CompletedActions    *[]string
	AnalysisFailed      *bool
	SourceURL           *string
	CoverImage          *string
	CaptureID           *int64
	References          *[]Reference
	Type                *string
	TLDR                *string
	WhyCare             *string
	Claims              *[]string
	OpenQuestions       *[]string
	Signals             *Signals
	Worthiness          *Worthiness
	ActionsSource       *string
	ResearchVerdict     *string
	ResearchConfidence  *string
	SuggestedHorizon    *string
	SuggestedTags       *[]string
	ResearchState       *string
	SourceChannel       *string
	SourceChannelChatID *string
	SourceChannelMsgID  *string
}

type TagPair struct {
	A      string `json:"a"`
	B      string `json:"b"`
	Weight int    `json:"weight"`
}
