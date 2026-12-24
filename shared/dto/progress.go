package dto

// ToolProgress reports a measured phase. Total is zero when no denominator is known.
type ToolProgress struct {
	Detail    string `json:"detail,omitempty"`
	Phase     string `json:"phase"`
	Completed int    `json:"completed,omitempty"`
	Total     int    `json:"total,omitempty"`
}
