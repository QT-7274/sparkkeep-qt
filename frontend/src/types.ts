export type ViewMode = 'triage' | 'boards' | 'digest' | 'playbooks';

export type ReferenceKind =
  | 'url'
  | 'repo'
  | 'tool'
  | 'product'
  | 'person'
  | 'org'
  | 'paper'
  | 'other';

export interface Reference {
  kind: ReferenceKind;
  label: string;
  url?: string;
}

export type CanonicalCardType =
  | 'article'
  | 'video'
  | 'book'
  | 'guide'
  | 'product'
  | 'place'
  | 'idea'
  | 'quote'
  | 'tool'
  | 'repo'
  | 'paper'
  | 'company'
  | 'claim'
  | 'tutorial'
  | 'collection'
  | 'other';

export type CardType = CanonicalCardType | (string & {});

export interface CardSignals {
  extraction?: 'full' | 'partial' | 'thin' | string;
  promo?: boolean;
  source_quality?: 'primary' | 'secondary' | 'social' | 'unknown' | string;
  published_at?: string;
}

export interface CardWorthiness {
  level?: 'high' | 'medium' | 'low' | string;
  reason?: string;
}

export interface CardComment {
  id: number;
  card_id: number;
  content: string;
  created_at: string;
}

export interface Capture {
  id: number;
  kind?: string;
  source_url?: string;
  title?: string;
  description?: string;
  text?: string;
  caption?: string;
  transcript?: string;
  image_digest?: string;
  cover_image?: string;
  article_html?: string;
  article_truncated?: boolean;
  normalized_url?: string;
  notes?: string[];
  created_at?: string;
}

export interface Card {
  id: number;
  capture_id?: number | null;
  title: string;
  summary: string;
  horizon: 'short-term' | 'medium-term' | 'long-term';
  status: 'inbox' | 'researching' | 'review' | 'to-do' | 'in-progress' | 'done' | 'shelved' | 'dismissed';
  source_url: string;
  source_note: string;
  cover_image?: string;
  tags: string[];
  references?: Reference[];
  type?: CardType | string;
  tldr?: string;
  why_care?: string;
  claims?: string[];
  open_questions?: string[];
  signals?: CardSignals;
  worthiness?: CardWorthiness;
  executive_summary?: string;
  value_proposition?: string;
  proposed_actions?: string[];
  completed_actions?: string[];
  actions_source?: 'triage' | 'research' | 'user' | string;
  analysis_failed?: boolean;
  research_verdict?: 'pursue' | 'watch' | 'skip' | string;
  research_confidence?: 'high' | 'medium' | 'low' | string;
  suggested_horizon?: string;
  suggested_tags?: string[];
  research_state?: 'none' | 'queued' | 'running' | 'done' | 'failed' | string;
  source_channel?: string;
  source_channel_chat_id?: string;
  source_channel_msg_id?: string;
  created_at: string;
  updated_at: string;
  comments?: CardComment[];
}

export interface ChannelInfo {
  id: string;
  name: string;
  enabled: boolean;
  chat_id?: string;
  channel_id?: string;
  gateway_url?: string;
  channel?: string;
  target?: string;
  has_token?: boolean;
  has_webhook?: boolean;
  capabilities?: {
    buttons: boolean;
    reactions: boolean;
    markdown: string;
  };
}

export interface ClaimVerdict {
  claim: string;
  status: 'supported' | 'disputed' | 'unverified';
  rationale: string;
  sources: string[];
}

export interface LandscapeItem {
  name: string;
  url?: string;
  one_liner: string;
  how_it_differs: string;
  sources: string[];
}

export interface ResearchVerdict {
  recommendation: 'pursue' | 'watch' | 'skip';
  for_whom: string;
  risks: string[];
  confidence: 'high' | 'medium' | 'low';
  next_actions: string[];
  suggested_horizon?: string;
  suggested_tags?: string[];
}

export interface ResearchResult {
  claims: ClaimVerdict[];
  landscape: LandscapeItem[];
  verdict?: ResearchVerdict;
}

export interface Tag {
  name: string;
  count: number;
}

export interface DayGroup {
  date: string;
  cards: Card[];
}

export interface DigestData {
  ok: boolean;
  week_total: number;
  prev_total?: number;
  wow_delta_percent?: number;
  by_status: Record<string, number>;
  by_horizon?: Record<string, number>;
  weekly_wins?: Card[];
  prev_wins?: number;
  completed_actions_count?: number;
  research_harvest?: Card[];
  stale_count?: number;
  stale_cards?: Card[];
  synthesis?: DigestSynthesisResult;
  days: DayGroup[];
}

export interface DigestSynthesisTheme {
  title: string;
  summary: string;
  card_ids?: number[];
}

export interface DigestFocusRecommendation {
  card_id: number;
  title?: string;
  reason?: string;
  rationale?: string;
  priority?: string;
}

export interface DigestSynthesisResult {
  ok: boolean;
  briefing: string;
  wins_narrative?: string;
  themes?: DigestSynthesisTheme[];
  next_focus?: DigestFocusRecommendation[];
  model?: string;
  generated_at?: string;
}

export interface ResearchStep {
  id: string;
  status: 'running' | 'done' | 'failed' | 'skipped' | 'queued' | string;
  started_at?: string;
  finished_at?: string;
  note?: string;
}

export interface ResearchSource {
  id: string;
  url: string;
  title: string;
  fetched_at?: string;
  origin: string;
  clipped_text?: string;
  questions?: string[];
}

export interface ResearchQuestion {
  id: string;
  question: string;
  query: string;
  prefer_domains?: string[];
}

export interface ResearchPlan {
  questions: ResearchQuestion[];
}

export interface ResearchItem {
  id: number;
  card_id: number;
  status: 'queued' | 'running' | 'done' | 'failed';
  query: string;
  findings: string;
  error?: string;
  steps?: ResearchStep[];
  sources?: ResearchSource[];
  plan?: ResearchPlan;
  result?: ResearchResult;
  tokens?: number;
  feedback_rating?: 'thumbs_up' | 'thumbs_down';
  feedback_comment?: string;
  feedback_at?: string;
  queue_position?: number;
  scheduled_for?: string;
  batch_id?: string;
  created_at: string;
}

export interface ResearchRuleFilter {
  status?: string;
  worthiness?: string;
  type?: string;
  tags?: string[];
  max_age_hours?: number;
}

export interface ResearchRule {
  id: string;
  name: string;
  enabled: boolean;
  time: string; // "HH:MM" e.g. "02:00"
  filters: ResearchRuleFilter;
  max_cards: number;
  playbook_id?: number;
  last_run_at?: string;
}

export interface QuietWindowConfig {
  enabled: boolean;
  start: string;
  end: string;
}

export interface StepMetric {
  step: string;
  runs: number;
  success: number;
  failed: number;
  success_rate: number;
}

export interface FeedbackMetrics {
  total: number;
  thumbs_up: number;
  thumbs_down: number;
  thumbs_up_ratio: number;
}

export interface PipelineMetrics {
  captures_count: number;
  cards_count: number;
  triage_by_status: Record<string, number>;
  median_inbox_time_seconds: number;
  research_conversion_rate: number;
  runs_by_playbook: Record<string, number>;
  step_metrics: StepMetric[];
  feedback: FeedbackMetrics;
  avg_tokens: number;
  avg_tokens_by_role?: Record<string, number>;
}


export interface CardFilter {
  horizon?: string;
  status?: string;
  tag?: string;
  q?: string;
  stale_days?: number;
  limit?: number;
  offset?: number;
}

export interface SetupStatus {
  ok: boolean;
  is_configured: boolean;
  has_auth: boolean;
  has_llm_key: boolean;
  llm_base?: string;
  llm_model?: string;
}

export interface SetupPayload {
  auth_token?: string;
  llm_base?: string;
  llm_key?: string;
  llm_model?: string;
}

export interface LLMProfile {
  id: string;
  name: string;
  base_url: string;
  model: string;
  has_key: boolean;
  is_default: boolean;
}

export interface LLMProfileInput {
  id?: string;
  name: string;
  base_url: string;
  model: string;
  api_key?: string;
  is_default?: boolean;
}

export type LLMRole = 'triage' | 'vision' | 'research_plan' | 'research_synthesis' | 'digest_synthesis';
export type LLMRolesMapping = Record<string, string>;

export interface CustomStepConfig {
  instruction?: string;
  output_heading?: string;
  inputs?: string[];
  tool_policy?: 'none' | 'search';
  role?: 'research_plan' | 'research_synthesis';
  max_queries?: number;
  use_profile?: boolean;
}

export interface UserProfile {
  goals?: string;
  skills?: string[];
  stack?: string[];
  interests?: string[];
  constraints?: string;
  language?: string;
}

export interface PlaybookStep {
  id?: number;
  playbook_id?: number;
  position: number;
  kind: string;
  name: string;
  enabled: boolean;
  config: CustomStepConfig;
}

export interface Playbook {
  id: number;
  name: string;
  description: string;
  is_builtin: boolean;
  card_types: string[];
  version: number;
  created_at?: string;
  updated_at?: string;
  steps: PlaybookStep[];
}

export interface StepLibraryTemplate {
  id: string;
  icon: string;
  name: string;
  description: string;
  heading: string;
  instruction: string;
  tool_policy: 'none' | 'search';
  role: 'research_plan' | 'research_synthesis';
  inputs: string[];
  max_queries: number;
}

export interface Settings {
  interface_locale?: string;
  card_types?: string[];
  llm_base?: string;
  llm_model?: string;
  has_llm_key: boolean;
  has_auth_token: boolean;
  llm_profiles?: LLMProfile[];
  llm_roles?: Record<string, string>;
  llm_token_caps?: Record<string, number>;
  default_playbook_id?: number | null;
  user_profile?: UserProfile;
  has_tg_token?: boolean;
  tg_chat_id?: string;
  openclaw_url?: string;
  openclaw_channel?: string;
  openclaw_target?: string;
  openclaw_enabled?: boolean;
  has_openclaw_token?: boolean;
  discord_channel_id?: string;
  has_discord_token?: boolean;
  has_discord_public_key?: boolean;
  has_slack_webhook?: boolean;
  has_slack_bot_token?: boolean;
  slack_channel_id?: string;
  obsidian_vault_path?: string;
  obsidian_auto_export?: boolean;
  notion_token?: string;
  notion_database_id?: string;
  notion_auto_export?: boolean;
  client_intents_enabled?: string;
  github_repo?: string;
  joplin_mode?: "server" | "clipper";
  joplin_base_url?: string;
  joplin_token?: string;
  joplin_email?: string;
  joplin_password?: string;
  joplin_auto_export?: boolean;
}

