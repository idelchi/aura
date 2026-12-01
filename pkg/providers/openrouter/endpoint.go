package openrouter

import (
	"net/http"
	"net/url"
	"strings"
)

// endpointTransport adapts Fantasy's fixed OpenRouter endpoint to the configured
// base URL. It can be removed when Fantasy exposes an OpenRouter WithBaseURL option.
type endpointTransport struct {
	base   http.RoundTripper
	source *url.URL
	target *url.URL
}

func (t *endpointTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	prefix := t.source.EscapedPath() + "/"
	if r.URL.Scheme != t.source.Scheme || r.URL.Host != t.source.Host ||
		!strings.HasPrefix(r.URL.EscapedPath(), prefix) {
		return t.base.RoundTrip(r)
	}

	req := r.Clone(r.Context())
	req.URL = t.target.JoinPath(strings.TrimPrefix(r.URL.EscapedPath(), prefix))
	req.URL.RawQuery = r.URL.RawQuery
	req.URL.ForceQuery = r.URL.ForceQuery
	req.Host = req.URL.Host
	return t.base.RoundTrip(req)
}
