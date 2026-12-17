package api

import (
	"bytes"
	"encoding/base64"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/cbioportal/cbioportal-go/internal/api/core"
	"github.com/cbioportal/cbioportal-go/internal/config"
)

// The frontend reaches OncoKB through an obfuscated proxy: the path, query
// parameters and body are base64-encoded, and the response is returned as a
// base64-encoded JSON string. The proxy adds the portal's OncoKB token, if any.

const oncokbProxyPrefix = "/proxy/A8F74CD7851BDEE8DCD2E86AB4E2A711/"

const oncokbUserAgreement = "I/We do NOT use this obfuscated proxy to programmatically obtain private OncoKB data. " +
	"I/We know that I/we should get a valid data access token by registering at https://www.oncokb.org/account/register."

func (s *State) routeProxy(mux *http.ServeMux) {
	mux.HandleFunc(oncokbProxyPrefix, s.oncokbProxy)
	mux.HandleFunc("/proxy/dev/oncokb/", s.oncokbDevProxy)
}

// oncokbBaseURL is the OncoKB API the proxy sends to (Opts.OncoKBURL).
func (s *State) oncokbBaseURL() string {
	if u := s.Opts.OncoKBURL; u != "" {
		return strings.TrimSuffix(u, "/")
	}
	return "https://public.api.oncokb.org/api/v1"
}

// decodeB64 decodes leniently like commons-codec: characters outside the
// base64 alphabet (quotes, whitespace) are ignored and padding is optional.
func decodeB64(s string) string {
	return string(decodeB64Bytes([]byte(s)))
}

func decodeB64Bytes(src []byte) []byte {
	clean := make([]byte, 0, len(src))
	for _, c := range src {
		switch {
		case (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '+' || c == '/':
			clean = append(clean, c)
		case c == '-':
			clean = append(clean, '+')
		case c == '_':
			clean = append(clean, '/')
		}
	}
	out := make([]byte, base64.RawStdEncoding.DecodedLen(len(clean)))
	n, _ := base64.RawStdEncoding.Decode(out, clean)
	return out[:n]
}

func (s *State) oncokbProxy(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Proxy-User-Agreement") != oncokbUserAgreement {
		core.ReadBody(r, nil)
		http.Error(w, "Fair Usage Agreement is missing", http.StatusBadRequest)
		return
	}
	raw, _ := core.ReadAllBody(r)
	var body []byte
	if len(raw) > 0 {
		body = decodeB64Bytes(raw)
	}
	path := decodeB64(strings.TrimPrefix(r.URL.Path, oncokbProxyPrefix))
	query := url.Values{}
	for k, vs := range r.URL.Query() {
		for _, v := range vs {
			query.Add(decodeB64(k), decodeB64(v))
		}
	}
	if !safeProxyPath(path) {
		http.Error(w, "Invalid proxy path", http.StatusBadRequest)
		return
	}
	resp, err := oncokbExchange(r, s.oncokbBaseURL(), path, query.Encode(), body, config.OncoKBToken(config.EffectiveProperties(s.Props, s.PropsReplaceDefaults)))
	if err != nil {
		core.Fail(w, r, err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		msg, _ := io.ReadAll(resp.Body)
		http.Error(w, string(msg), resp.StatusCode)
		return
	}
	// The response is re-encoded as it arrives: a quoted base64 string.
	w.Header().Set("Content-Type", "application/json")
	w.Write([]byte{'"'})
	enc := base64.NewEncoder(base64.StdEncoding, w)
	if _, err := io.Copy(enc, resp.Body); err != nil {
		core.LogServerError(r, "proxied response aborted", err)
		panic(http.ErrAbortHandler)
	}
	enc.Close()
	w.Write([]byte{'"'})
}

// oncokbDevProxy forwards plain (unencoded) requests with the caller's token.
func (s *State) oncokbDevProxy(w http.ResponseWriter, r *http.Request) {
	body, _ := core.ReadAllBody(r)
	token := r.Header.Get("X-Proxy-User-Agreement")
	if token == "" {
		token = "NA"
	}
	path := strings.TrimPrefix(r.URL.Path, "/proxy/dev/oncokb")
	if !safeProxyPath(path) {
		http.Error(w, "Invalid proxy path", http.StatusBadRequest)
		return
	}
	resp, err := oncokbExchange(r, s.oncokbBaseURL(), path, r.URL.RawQuery, body, token)
	if err != nil {
		core.Fail(w, r, err)
		return
	}
	defer resp.Body.Close()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	if _, err := io.Copy(w, resp.Body); err != nil {
		core.LogServerError(r, "proxied response aborted", err)
		panic(http.ErrAbortHandler)
	}
}

// safeProxyPath reports whether a path stays on the proxied API's own paths:
// no query or fragment, no backslash or control character, no encoded dot or
// slash, and no "." or ".." segment that could climb out of the API prefix.
func safeProxyPath(path string) bool {
	if strings.ContainsAny(path, "?#\\") {
		return false
	}
	for _, c := range path {
		if c < 0x20 || c == 0x7f {
			return false
		}
	}
	lower := strings.ToLower(path)
	if strings.Contains(lower, "%2e") || strings.Contains(lower, "%2f") || strings.Contains(lower, "%5c") {
		return false
	}
	for _, seg := range strings.Split(path, "/") {
		if seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// oncokbClient has no overall timeout, like the RestTemplate of Java's
// ProxyController: large annotation batches can take minutes. Each exchange
// is bound to its incoming request's context, so a client that gives up
// cancels the upstream call.
var oncokbClient = &http.Client{}

// oncokbExchange sends the request to OncoKB and returns the response with
// its body unread; the caller closes it.
func oncokbExchange(r *http.Request, base, path, query string, body []byte, token string) (*http.Response, error) {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	target := base + path
	if query != "" {
		target += "?" + query
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, target, rd)
	if err != nil {
		return nil, err
	}
	if ct := r.Header.Get("Content-Type"); ct != "" {
		req.Header.Set("Content-Type", ct)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return oncokbClient.Do(req)
}
