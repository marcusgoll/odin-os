package router

type Config struct {
	HighConfidenceThreshold   float64
	MediumConfidenceThreshold float64
	ModelKey                  string
	ProviderModelID           string
	MaxRetries                int
}

type SkillSummary struct {
	Key        string
	IndexLine  string
	Summary    string
	Tags       []string
	AppliesTo  []string
	Strictness string
	Enabled    bool
}

type IndexEntry struct {
	Key       string
	IndexLine string
	Tags      []string
	AppliesTo []string
}

type MatchRequest struct {
	Task         string
	Context      map[string]any
	ForceConfirm bool
}

type MatchResult struct {
	SkillKey         string
	Confidence       float64
	StructuredInput  map[string]any
	Reasoning        string
	MatchedIndexLine string
}

type Prompt struct {
	System string
	User   string
}

type LLMResponse struct {
	Body []byte
}
