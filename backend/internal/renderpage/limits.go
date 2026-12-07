package renderpage

const (
	// MaxSourceBytes bounds agent-authored UTF-8 HTML before local images are embedded.
	MaxSourceBytes = 5 << 20
	// MaxExpandedBytes bounds the complete page after local image embedding.
	MaxExpandedBytes = 25 << 20
	// MaxPublishBodyBytes allows the source to expand sixfold in JSON (\uXXXX),
	// plus base64 images within MaxExpandedBytes and bounded metadata overhead.
	// This is a render-publish transport bound, not a page or attachment limit.
	MaxPublishBodyBytes = MaxExpandedBytes + 5*MaxSourceBytes + (64 << 10)
)
