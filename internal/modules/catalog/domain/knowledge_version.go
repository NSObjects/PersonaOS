package domain

// KnowledgeSourceRevision describes one immutable revision of an independently
// managed source. Revision refers to the indexed source version; SourceID stays
// stable when the source is replaced. ContentSHA256 describes the original input,
// not the generated documents or embedding configuration.
type KnowledgeSourceRevision struct {
	SourceID      string `json:"source_id"`
	Revision      string `json:"revision"`
	Name          string `json:"name"`
	ContentSHA256 string `json:"content_sha256"`
}
