package workbench

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"sync"
)

const (
	VirtualStatusOK          = "VIRTUAL_WORKBENCH_OK"
	VirtualStatusFetchFailed = "FETCH_FAILED"
)

// TokenEstimator estimates LLM token usage for a UTF-8 string.
type TokenEstimator func(text string) int

func defaultEstimateTokens(s string) int {
	if len(s) == 0 {
		return 0
	}
	return (len(s) + 3) / 4
}

// IsSchemeURI reports whether raw begins with an RFC 3986 URI scheme followed by "://"
// (e.g. "wiki://en/Hurrian_songs.md" or "https://..."), distinguishing virtual URIs from relative disk paths.
func IsSchemeURI(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	idx := strings.Index(trimmed, "://")
	if idx <= 1 {
		return false
	}
	for i := range idx {
		ch := trimmed[i]
		if i == 0 {
			if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z')) {
				return false
			}
			continue
		}
		if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '+' || ch == '-' || ch == '.') {
			return false
		}
	}
	return true
}

type VirtualReadOptions struct {
	Format    string // Optional override: "markdown", "xml", "html"
	Section   string // Optional section anchor override
	MaxTokens int    // 0 = provider default
}

type VirtualItem struct {
	URI        string // Canonical virtual path, e.g. "wiki://en/Epic_of_Gilgamesh.md"
	Title      string
	SourceURL  string // Real external link for attribution, e.g. "https://en.wikipedia.org/wiki/Epic_of_Gilgamesh"
	RevisionID string
	Format     string
	Content    string
	TokenCount int
	Truncated  bool
	Status     string // VirtualStatusOK or VirtualStatusFetchFailed
	Error      string
}

// VirtualProvider resolves virtual workbench items for a scheme (e.g. "wiki")
// or matching ContextSource kinds/URLs (e.g. kind="wikipedia" or https://*.wikipedia.org/...).
type VirtualProvider interface {
	Scheme() string
	MatchSource(kind string, rawURI string) (canonicalVirtualURI string, matched bool)
	Read(ctx context.Context, uri string, opts VirtualReadOptions) (VirtualItem, error)
}

type VirtualRegistry struct {
	mu        sync.RWMutex
	providers map[string]VirtualProvider
	order     []string
}

func NewVirtualRegistry() *VirtualRegistry {
	return &VirtualRegistry{
		providers: make(map[string]VirtualProvider),
	}
}

func (r *VirtualRegistry) Add(p VirtualProvider) {
	if r == nil || p == nil {
		return
	}
	scheme := strings.ToLower(strings.TrimSpace(p.Scheme()))
	if scheme == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.providers[scheme]; !exists {
		r.order = append(r.order, scheme)
	}
	r.providers[scheme] = p
}

// Match checks whether an incoming ContextSource (kind + URL) or virtual URI belongs to a registered VirtualProvider.
func (r *VirtualRegistry) Match(kind string, rawURI string) (VirtualProvider, string, bool) {
	if r == nil {
		return nil, "", false
	}
	trimmedURI := strings.TrimSpace(rawURI)
	if trimmedURI == "" {
		return nil, "", false
	}

	r.mu.RLock()
	defer r.mu.RUnlock()

	if u, err := url.Parse(trimmedURI); err == nil && u.Scheme != "" {
		if p, ok := r.providers[strings.ToLower(u.Scheme)]; ok {
			if vURI, matched := p.MatchSource(kind, trimmedURI); matched {
				return p, vURI, true
			}
			return p, trimmedURI, true
		}
	}

	for _, scheme := range r.order {
		p := r.providers[scheme]
		if vURI, matched := p.MatchSource(kind, trimmedURI); matched {
			return p, vURI, true
		}
	}
	return nil, "", false
}

// ReadOrFailureStub resolves rawURI via its matching provider. On upstream/cache failure
// (other than caller context cancellation), it returns a non-breaking FETCH_FAILED stub
// so the LLM can judge whether the source is vital or supplementary while attaching failure status.
func (r *VirtualRegistry) ReadOrFailureStub(
	ctx context.Context,
	kind string,
	rawURI string,
	fallbackTitle string,
	opts VirtualReadOptions,
) (VirtualItem, bool, error) {
	provider, virtualURI, ok := r.Match(kind, rawURI)
	if !ok {
		return VirtualItem{}, false, nil
	}

	item, err := provider.Read(ctx, virtualURI, opts)
	if err == nil {
		if item.Status == "" {
			item.Status = VirtualStatusOK
		}
		if item.Title == "" {
			item.Title = fallbackTitle
		}
		return item, true, nil
	}

	if ctx != nil && ctx.Err() != nil {
		return VirtualItem{}, true, ctx.Err()
	}

	sourceURL := strings.TrimSpace(rawURI)
	stub := FormatFailedVirtualStub(virtualURI, fallbackTitle, sourceURL, err)
	return stub, true, nil
}

func FormatFailedVirtualStub(virtualURI, title, sourceURL string, cause error) VirtualItem {
	errMsg := "unavailable"
	if cause != nil {
		errMsg = strings.TrimSpace(cause.Error())
	}
	var b strings.Builder
	b.WriteString("---\n")
	if sourceURL != "" {
		fmt.Fprintf(&b, "source: %s\n", sourceURL)
	}
	if title != "" {
		fmt.Fprintf(&b, "title: %q\n", title)
	}
	b.WriteString("status: FETCH_FAILED\n")
	fmt.Fprintf(&b, "error: %q\n", errMsg)
	b.WriteString("---\n\n")
	b.WriteString("[Virtual Workbench Notice: This requested reference source failed to load and no local cached copy was available.\n")
	b.WriteString("- If this source is vital to answering the user's primary request, stop immediately and tell the user it could not be retrieved rather than guessing.\n")
	b.WriteString("- If this source is supplementary, answer the rest of the prompt normally and note briefly that this source was unavailable.]\n")

	body := b.String()
	return VirtualItem{
		URI:        virtualURI,
		Title:      title,
		SourceURL:  sourceURL,
		Content:    body,
		TokenCount: defaultEstimateTokens(body),
		Status:     VirtualStatusFetchFailed,
		Error:      errMsg,
	}
}
