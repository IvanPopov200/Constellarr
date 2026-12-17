package cardigann

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
)

// ErrReleaseUnavailable reports that a tracker download link returned 404 or 410.
var ErrReleaseUnavailable = errors.New("release is no longer available")

type httpStatusError struct{ code int }

func (e httpStatusError) Error() string { return fmt.Sprintf("tracker returned HTTP %d", e.code) }

func classifyDownloadError(err error) error {
	var status httpStatusError
	if errors.As(err, &status) && (status.code == http.StatusNotFound || status.code == http.StatusGone) {
		return fmt.Errorf("%s: %w", err, ErrReleaseUnavailable)
	}
	return err
}

const (
	maxResponseBytes = 8 << 20
	maxRedirects     = 5
	requestTimeout   = 20 * time.Second
	userAgent        = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

type StoredCookie struct {
	Name     string    `json:"name"`
	Value    string    `json:"value"`
	Domain   string    `json:"domain,omitempty"`
	Path     string    `json:"path,omitempty"`
	Expires  time.Time `json:"expires,omitempty"`
	Secure   bool      `json:"secure,omitempty"`
	HttpOnly bool      `json:"httpOnly,omitempty"`
}

type Session struct {
	Cookies []StoredCookie `json:"cookies,omitempty"`
}

type Result struct {
	GUID                 string
	Title                string
	Link                 string
	Magnet               string
	InfoHash             string
	Size                 int64
	Seeders              int
	Leechers             int
	Category             string
	Published            time.Time
	Private              bool
	NeedsDownloadResolve bool
}

type Executor struct {
	Client        *http.Client
	AllowLoopback bool
}

func NewExecutor() *Executor {
	return &Executor{}
}

func (e *Executor) httpClient(jar http.CookieJar, allowed map[string]bool, followRedirects bool) *http.Client {
	var baseTransport http.RoundTripper
	if e.Client != nil && e.Client.Transport != nil {
		baseTransport = e.Client.Transport
	} else {
		dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
		baseTransport = &http.Transport{
			Proxy: http.ProxyFromEnvironment,
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				if e.AllowLoopback {
					return dialer.DialContext(ctx, network, addr)
				}
				return safeDialContext(ctx, dialer, network, addr)
			},
			TLSHandshakeTimeout: 10 * time.Second,
			IdleConnTimeout:     30 * time.Second,
		}
	}
	return &http.Client{
		Transport: baseTransport,
		Jar:       jar,
		Timeout:   requestTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme == "magnet" {
				return http.ErrUseLastResponse
			}
			if !followRedirects {
				return http.ErrUseLastResponse
			}
			if len(via) >= maxRedirects {
				return errors.New("cardigann: too many redirects")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return errors.New("cardigann: unsupported redirect scheme")
			}
			if !hostAllowed(req.URL.Hostname(), allowed) {
				req.Header.Del("Authorization")
				req.Header.Del("Cookie")
			}
			return nil
		},
	}
}

func safeDialContext(ctx context.Context, dialer *net.Dialer, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	for _, ipAddr := range ips {
		if isBlockedIP(ipAddr.IP) {
			return nil, fmt.Errorf("cardigann: refusing connection to private address %s", host)
		}
	}
	var lastErr error
	for _, ipAddr := range ips {
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ipAddr.IP.String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("cardigann: no addresses resolved")
	}
	return nil, lastErr
}

func isBlockedIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified()
}

func hostAllowed(host string, allowed map[string]bool) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" {
		return false
	}
	if allowed[h] {
		return true
	}
	for domain := range allowed {
		if strings.HasSuffix(h, "."+domain) {
			return true
		}
	}
	return false
}

func newJar(baseURL *url.URL, session Session) (*cookiejar.Jar, []*http.Cookie) {
	jar, _ := cookiejar.New(nil)
	if len(session.Cookies) == 0 || baseURL == nil {
		return jar, nil
	}
	now := time.Now()
	cookies := make([]*http.Cookie, 0, len(session.Cookies))
	for _, sc := range session.Cookies {
		if !sc.Expires.IsZero() && now.After(sc.Expires) {
			continue
		}
		cookies = append(cookies, &http.Cookie{
			Name: sc.Name, Value: sc.Value, Domain: sc.Domain, Path: sc.Path,
			Expires: sc.Expires, Secure: sc.Secure, HttpOnly: sc.HttpOnly,
		})
	}
	jar.SetCookies(baseURL, cookies)
	return jar, cookies
}

func exportSession(jar *cookiejar.Jar, baseURL *url.URL, initial []*http.Cookie, extra []*http.Cookie) Session {
	byKey := map[string]StoredCookie{}
	add := func(c *http.Cookie) {
		if c == nil || c.Name == "" {
			return
		}
		key := strings.ToLower(c.Name) + "|" + c.Path
		if c.MaxAge < 0 {
			delete(byKey, key)
			return
		}
		byKey[key] = StoredCookie{
			Name: c.Name, Value: c.Value, Domain: c.Domain, Path: c.Path,
			Expires: c.Expires, Secure: c.Secure, HttpOnly: c.HttpOnly,
		}
	}
	for _, c := range initial {
		add(c)
	}
	if baseURL != nil {
		for _, c := range jar.Cookies(baseURL) {
			add(c)
		}
	}
	for _, c := range extra {
		add(c)
	}
	out := make([]StoredCookie, 0, len(byKey))
	for _, sc := range byKey {
		out = append(out, sc)
	}
	slices.SortFunc(out, func(a, b StoredCookie) int {
		return strings.Compare(a.Name, b.Name)
	})
	return Session{Cookies: out}
}

func (e *Executor) Login(ctx context.Context, def *Definition, cfg map[string]any, session Session) (Session, error) {
	base, err := parseBaseURL(def, cfg)
	if err != nil {
		return session, err
	}
	if def.Login == nil {
		return session, nil
	}
	allowed := def.AllowedHosts(cfg)
	jar, initial := newJar(base, session)
	client := e.httpClient(jar, allowed, true)
	data := NewTemplateData(cfg, "", def.AllCategoryIDs())
	var collected []*http.Cookie

	method := strings.ToLower(strings.TrimSpace(def.Login.Method))
	switch method {
	case "cookie":
		rawCookie := ""
		for _, kv := range def.Login.Inputs {
			if strings.EqualFold(kv.Key, "cookie") {
				rawCookie, err = RenderTemplate(kv.Value, data)
				if err != nil {
					return session, err
				}
			}
		}
		if rawCookie == "" {
			rawCookie, _ = cfg["cookie"].(string)
		}
		rawCookie = strings.TrimSpace(rawCookie)
		if rawCookie == "" {
			return session, errors.New("tracker cookie is required")
		}
		cookies := parseCookieHeader(rawCookie)
		if len(cookies) == 0 {
			return session, errors.New("tracker cookie is invalid")
		}
		jar.SetCookies(base, cookies)
		collected = append(collected, cookies...)

	case "form":
		loginPath, err := RenderTemplate(def.Login.Path, data)
		if err != nil {
			return session, err
		}
		target, err := resolveAllowed(base, loginPath, allowed)
		if err != nil {
			return session, err
		}
		pageBody, pageCookies, err := e.doRequest(ctx, client, http.MethodGet, target, nil, def.Login.Headers, data, def.Encoding)
		if err != nil {
			return session, err
		}
		collected = append(collected, pageCookies...)
		doc, err := goquery.NewDocumentFromReader(bytes.NewReader(pageBody))
		if err != nil {
			return session, err
		}
		formSel := def.Login.Form
		if formSel == "" {
			formSel = "form"
		}
		form := doc.Find(cleanSelector(formSel)).First()
		if form.Length() == 0 {
			return session, errors.New("tracker login form was not found")
		}
		values := url.Values{}
		form.Find("input").Each(func(_ int, input *goquery.Selection) {
			name, ok := input.Attr("name")
			if !ok || name == "" {
				return
			}
			t, _ := input.Attr("type")
			if strings.EqualFold(t, "checkbox") || strings.EqualFold(t, "radio") {
				if _, checked := input.Attr("checked"); !checked {
					return
				}
			}
			val, _ := input.Attr("value")
			values.Set(name, val)
		})
		for name, field := range def.Login.SelectorInputs {
			if extracted, ok := extractHTMLField(doc.Selection, field, data); ok {
				if len(field.Filters) > 0 {
					if filtered, fErr := ApplyFilters(extracted, field.Filters, data); fErr == nil {
						extracted = filtered
					}
				}
				values.Set(name, extracted)
			}
		}
		if err := applyInputs(values, def.Login.Inputs, data); err != nil {
			return session, err
		}
		submitTarget := target
		if def.Login.SubmitPath != "" {
			sp, err := RenderTemplate(def.Login.SubmitPath, data)
			if err != nil {
				return session, err
			}
			submitTarget, err = resolveAllowed(base, sp, allowed)
			if err != nil {
				return session, err
			}
		} else if action, ok := form.Attr("action"); ok && strings.TrimSpace(action) != "" {
			if resolved, rErr := resolveAllowed(target, action, allowed); rErr == nil {
				submitTarget = resolved
			}
		}
		respBody, postCookies, err := e.doRequest(ctx, client, http.MethodPost, submitTarget, strings.NewReader(values.Encode()), mergeHeaders(def.Login.Headers, map[string]Strings{"Content-Type": {"application/x-www-form-urlencoded"}}), data, def.Encoding)
		if err != nil {
			return session, err
		}
		collected = append(collected, postCookies...)
		if err := checkErrors(respBody, def.Login.Error, data); err != nil {
			return session, err
		}

	case "post":
		loginPath, err := RenderTemplate(def.Login.Path, data)
		if err != nil {
			return session, err
		}
		target, err := resolveAllowed(base, loginPath, allowed)
		if err != nil {
			return session, err
		}
		values := url.Values{}
		if err := applyInputs(values, def.Login.Inputs, data); err != nil {
			return session, err
		}
		respBody, postCookies, err := e.doRequest(ctx, client, http.MethodPost, target, strings.NewReader(values.Encode()), mergeHeaders(def.Login.Headers, map[string]Strings{"Content-Type": {"application/x-www-form-urlencoded"}}), data, def.Encoding)
		if err != nil {
			return session, err
		}
		collected = append(collected, postCookies...)
		if err := checkErrors(respBody, def.Login.Error, data); err != nil {
			return session, err
		}

	case "get", "":
		if def.Login.Path != "" {
			loginPath, err := RenderTemplate(def.Login.Path, data)
			if err != nil {
				return session, err
			}
			target, err := resolveAllowed(base, loginPath, allowed)
			if err != nil {
				return session, err
			}
			q := target.Query()
			if err := applyInputs(q, def.Login.Inputs, data); err != nil {
				return session, err
			}
			target.RawQuery = q.Encode()
			headers := mergeHeaders(def.Search.Headers, def.Login.Headers)
			respBody, getCookies, err := e.doRequest(ctx, client, http.MethodGet, target, nil, headers, data, def.Encoding)
			if err != nil {
				return session, err
			}
			collected = append(collected, getCookies...)
			if err := checkErrors(respBody, def.Login.Error, data); err != nil {
				return session, err
			}
		}
	}

	if def.Login.Test != nil && def.Login.Test.Path != "" {
		testPath, err := RenderTemplate(def.Login.Test.Path, data)
		if err != nil {
			return session, err
		}
		target, err := resolveAllowed(base, testPath, allowed)
		if err != nil {
			return session, err
		}
		headers := mergeHeaders(def.Search.Headers, def.Login.Headers)
		testBody, testCookies, err := e.doRequest(ctx, client, http.MethodGet, target, nil, headers, data, def.Encoding)
		if err != nil {
			return session, err
		}
		collected = append(collected, testCookies...)
		if err := checkErrors(testBody, def.Login.Error, data); err != nil {
			return session, err
		}
		if def.Login.Test.Selector != "" {
			doc, err := goquery.NewDocumentFromReader(bytes.NewReader(testBody))
			if err != nil {
				return session, err
			}
			if doc.Find(cleanSelector(def.Login.Test.Selector)).Length() == 0 {
				return session, errors.New("tracker rejected these credentials or session expired")
			}
		}
	}

	return exportSession(jar, base, initial, collected), nil
}

func (e *Executor) Search(ctx context.Context, def *Definition, cfg map[string]any, session Session, query string) ([]Result, Session, error) {
	base, err := parseBaseURL(def, cfg)
	if err != nil {
		return nil, session, err
	}
	if def.Login != nil && len(session.Cookies) == 0 && strings.ToLower(def.Login.Method) != "get" {
		session, err = e.Login(ctx, def, cfg, session)
		if err != nil {
			return nil, session, err
		}
	}
	results, updated, err := e.runSearch(ctx, def, cfg, base, session, query)
	if err != nil && def.Login != nil && errors.Is(err, errAuthRequired) {
		session, loginErr := e.Login(ctx, def, cfg, Session{})
		if loginErr != nil {
			return nil, updated, loginErr
		}
		return e.runSearch(ctx, def, cfg, base, session, query)
	}
	return results, updated, err
}

var errAuthRequired = errors.New("tracker authentication required")

func (e *Executor) runSearch(ctx context.Context, def *Definition, cfg map[string]any, base *url.URL, session Session, query string) ([]Result, Session, error) {
	allowed := def.AllowedHosts(cfg)
	jar, initial := newJar(base, session)
	keywords := strings.TrimSpace(query)
	baseData := NewTemplateData(cfg, keywords, def.AllCategoryIDs())
	if keywords != "" && len(def.Search.KeywordsFilters) > 0 {
		if filtered, err := ApplyFilters(keywords, def.Search.KeywordsFilters, baseData); err == nil {
			keywords = strings.TrimSpace(filtered)
			baseData.Keywords = keywords
			baseData.Query.Q = keywords
			baseData.Query.Keywords = keywords
		}
	}

	var (
		all       []Result
		collected []*http.Cookie
	)
	for i, sp := range def.Search.Paths {
		if i > 0 && def.RequestDelay > 0 {
			delay := min(time.Duration(def.RequestDelay*float64(time.Second)), 5*time.Second)
			select {
			case <-ctx.Done():
				return nil, session, ctx.Err()
			case <-time.After(delay):
			}
		}
		pathStr, err := RenderTemplate(sp.Path, baseData)
		if err != nil {
			return nil, session, err
		}
		target, err := resolveAllowed(base, pathStr, allowed)
		if err != nil {
			return nil, session, err
		}
		methodStr := sp.Method
		if methodStr == "" {
			methodStr = http.MethodGet
		} else {
			methodStr, err = RenderTemplate(methodStr, baseData)
			if err != nil {
				return nil, session, err
			}
			methodStr = strings.ToUpper(strings.TrimSpace(methodStr))
		}
		mergedInputs := mergeOrderedMaps(def.Search.Inputs, sp.Inputs)
		rawQuery, err := buildInputs(mergedInputs, baseData, def.Search.AllowEmptyInputs)
		if err != nil {
			return nil, session, err
		}
		var reqBody io.Reader
		headers := def.Search.Headers
		if methodStr == http.MethodPost {
			reqBody = strings.NewReader(rawQuery)
			headers = mergeHeaders(headers, map[string]Strings{"Content-Type": {"application/x-www-form-urlencoded"}})
		} else if rawQuery != "" {
			if target.RawQuery != "" {
				target.RawQuery += "&" + rawQuery
			} else {
				target.RawQuery = rawQuery
			}
		}
		client := e.httpClient(jar, allowed, true)
		body, respCookies, err := e.doRequest(ctx, client, methodStr, target, reqBody, headers, baseData, def.Encoding)
		if err != nil {
			return nil, session, err
		}
		collected = append(collected, respCookies...)
		respType := strings.ToLower(strings.TrimSpace(sp.Response.Type))
		if def.Login != nil && len(def.Login.Error) > 0 && (respType != "json" || !looksLikeJSON(body)) {
			if checkLoginRedirect(body, def.Login.Error, baseData) {
				return nil, exportSession(jar, base, initial, collected), errAuthRequired
			}
		}
		if err := checkErrors(body, def.Search.Error, baseData); err != nil {
			return nil, exportSession(jar, base, initial, collected), err
		}
		if sp.Response.NoResultsMessage != "" && bytes.Contains(body, []byte(sp.Response.NoResultsMessage)) {
			continue
		}
		var rows []map[string]string
		switch respType {
		case "json":
			rows, err = extractJSONRows(body, def, baseData)
		case "xml":
			rows, err = extractXMLRows(body, def, baseData)
		default:
			rows, err = extractHTMLRows(body, def, baseData)
		}
		if err != nil {
			return nil, exportSession(jar, base, initial, collected), err
		}
		for _, row := range rows {
			if !matchesRowFilters(row["title"], keywords, def.Search.Rows.Filters) {
				continue
			}
			if res, ok := resultFromRow(def, base, row); ok {
				all = append(all, res)
			}
		}
	}
	return all, exportSession(jar, base, initial, collected), nil
}

func (e *Executor) ResolveDownload(ctx context.Context, def *Definition, cfg map[string]any, session Session, rawURL string) ([]byte, string, Session, error) {
	base, err := parseBaseURL(def, cfg)
	if err != nil {
		return nil, "", session, err
	}
	allowed := def.AllowedHosts(cfg)
	jar, initial := newJar(base, session)
	client := e.httpClient(jar, allowed, true)
	data := NewTemplateData(cfg, "", def.AllCategoryIDs()).WithDownloadURI(rawURL)
	var collected []*http.Cookie

	target, err := resolveURL(base, rawURL)
	if err != nil {
		return nil, "", session, err
	}

	if def.Download != nil {
		var beforeBody []byte
		if def.Download.Before != nil && def.Download.Before.Path != "" {
			bPath, err := RenderTemplate(def.Download.Before.Path, data)
			if err != nil {
				return nil, "", session, err
			}
			bTarget, err := resolveAllowed(base, bPath, allowed)
			if err != nil {
				return nil, "", session, err
			}
			bMethod := strings.ToUpper(strings.TrimSpace(def.Download.Before.Method))
			if bMethod == "" {
				bMethod = http.MethodGet
			}
			bQuery, err := buildInputs(def.Download.Before.Inputs, data, false)
			if err != nil {
				return nil, "", session, err
			}
			var bBody io.Reader
			bHeaders := def.Search.Headers
			if bMethod == http.MethodPost {
				bBody = strings.NewReader(bQuery)
				bHeaders = mergeHeaders(bHeaders, map[string]Strings{"Content-Type": {"application/x-www-form-urlencoded"}})
			} else if bQuery != "" {
				bTarget.RawQuery = bQuery
			}
			var bErr error
			var c []*http.Cookie
			beforeBody, c, bErr = e.doRequest(ctx, client, bMethod, bTarget, bBody, bHeaders, data, def.Encoding)
			collected = append(collected, c...)
			if bErr != nil && def.Download.InfoHash != nil && def.Download.InfoHash.UseBeforeResponse {
				return nil, "", exportSession(jar, base, initial, collected), classifyDownloadError(bErr)
			}
		}

		needsPage := len(def.Download.Selectors) > 0 || (def.Download.InfoHash != nil && !def.Download.InfoHash.UseBeforeResponse)
		var pageDoc *goquery.Document
		if needsPage {
			if !hostAllowed(target.Hostname(), allowed) {
				return nil, "", session, errors.New("cardigann: download page host is outside tracker definition")
			}
			headers := mergeHeaders(def.Search.Headers, def.Download.Headers)
			pageBody, c, err := e.doRequest(ctx, client, http.MethodGet, target, nil, headers, data, def.Encoding)
			if err != nil {
				return nil, "", exportSession(jar, base, initial, collected), classifyDownloadError(err)
			}
			collected = append(collected, c...)
			pageDoc, err = goquery.NewDocumentFromReader(bytes.NewReader(pageBody))
			if err != nil {
				return nil, "", exportSession(jar, base, initial, collected), err
			}
		}

		if def.Download.InfoHash != nil {
			infoDoc := pageDoc
			if def.Download.InfoHash.UseBeforeResponse {
				var err error
				infoDoc, err = goquery.NewDocumentFromReader(bytes.NewReader(beforeBody))
				if err != nil {
					return nil, "", exportSession(jar, base, initial, collected), err
				}
			}
			hash, ok := extractHTMLField(infoDoc.Selection, def.Download.InfoHash.Hash, data)
			if ok && len(def.Download.InfoHash.Hash.Filters) > 0 {
				hash, _ = ApplyFilters(hash, def.Download.InfoHash.Hash.Filters, data)
			}
			hash = strings.ToLower(strings.TrimSpace(hash))
			if validHexHash(hash) {
				title, _ := extractHTMLField(infoDoc.Selection, def.Download.InfoHash.Title, data)
				if title != "" && len(def.Download.InfoHash.Title.Filters) > 0 {
					title, _ = ApplyFilters(title, def.Download.InfoHash.Title.Filters, data)
				}
				magnet := "magnet:?xt=urn:btih:" + hash
				if title != "" {
					magnet += "&dn=" + url.QueryEscape(title)
				}
				return nil, magnet, exportSession(jar, base, initial, collected), nil
			}
			if len(def.Download.Selectors) == 0 {
				return nil, "", exportSession(jar, base, initial, collected), errors.New("could not extract torrent infohash from release page")
			}
		}

		if len(def.Download.Selectors) > 0 {
			var resolvedLink string
			for _, sel := range def.Download.Selectors {
				val, ok := extractHTMLField(pageDoc.Selection, sel, data)
				if !ok || val == "" {
					continue
				}
				if len(sel.Filters) > 0 {
					val, err = ApplyFilters(val, sel.Filters, data)
					if err != nil || val == "" {
						continue
					}
				}
				resolvedLink = strings.TrimSpace(val)
				break
			}
			if resolvedLink == "" {
				return nil, "", exportSession(jar, base, initial, collected), errors.New("could not find torrent download link on release page")
			}
			if strings.HasPrefix(strings.ToLower(resolvedLink), "magnet:") {
				return nil, resolvedLink, exportSession(jar, base, initial, collected), nil
			}
			target, err = resolveURL(target, resolvedLink)
			if err != nil {
				return nil, "", exportSession(jar, base, initial, collected), err
			}
		}
	}

	// Never send tracker cookies or auth headers to third-party download hosts.
	var dlHeaders map[string]Strings
	dlClient := client
	if hostAllowed(target.Hostname(), allowed) {
		dlHeaders = mergeHeaders(def.Search.Headers, def.DownloadHeaders())
	} else {
		dlClient = e.httpClient(nil, allowed, true)
	}
	dlMethod := http.MethodGet
	if def.Download != nil && strings.TrimSpace(def.Download.Method) != "" {
		dlMethod = strings.ToUpper(strings.TrimSpace(def.Download.Method))
	}
	payload, magnet, c, err := e.doDownload(ctx, dlClient, dlMethod, target, dlHeaders, data)
	collected = append(collected, c...)
	return payload, magnet, exportSession(jar, base, initial, collected), err
}

func (d *Definition) DownloadHeaders() map[string]Strings {
	if d.Download == nil {
		return nil
	}
	return d.Download.Headers
}

func (e *Executor) doRequest(ctx context.Context, client *http.Client, method string, target *url.URL, body io.Reader, headers map[string]Strings, data TemplateData, enc string) ([]byte, []*http.Cookie, error) {
	req, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml,application/json;q=0.9,*/*;q=0.8")
	for k, vals := range headers {
		req.Header.Del(k)
		for _, v := range vals {
			rendered, rErr := RenderTemplate(v, data)
			if rErr != nil {
				return nil, nil, rErr
			}
			req.Header.Add(k, rendered)
		}
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("tracker request failed: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
		return nil, res.Cookies(), fmt.Errorf("tracker returned HTTP %d: %w", res.StatusCode, errAuthRequired)
	}
	if res.StatusCode == http.StatusTooManyRequests {
		return nil, res.Cookies(), errors.New("the source is rate limiting requests (HTTP 429)")
	}
	if res.StatusCode < 200 || res.StatusCode >= 400 {
		return nil, res.Cookies(), httpStatusError{code: res.StatusCode}
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	if err != nil {
		return nil, res.Cookies(), err
	}
	if len(raw) > maxResponseBytes {
		return nil, res.Cookies(), errors.New("tracker response is too large")
	}
	decoded, err := decodeCharset(raw, enc)
	if err != nil {
		return raw, res.Cookies(), nil
	}
	return decoded, res.Cookies(), nil
}

func (e *Executor) doDownload(ctx context.Context, client *http.Client, method string, target *url.URL, headers map[string]Strings, data TemplateData) ([]byte, string, []*http.Cookie, error) {
	req, err := http.NewRequestWithContext(ctx, method, target.String(), nil)
	if err != nil {
		return nil, "", nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	for k, vals := range headers {
		req.Header.Del(k)
		for _, v := range vals {
			rendered, rErr := RenderTemplate(v, data)
			if rErr != nil {
				return nil, "", nil, rErr
			}
			req.Header.Add(k, rendered)
		}
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, "", nil, fmt.Errorf("torrent download failed: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 && res.StatusCode < 400 {
		loc := strings.TrimSpace(res.Header.Get("Location"))
		if strings.HasPrefix(strings.ToLower(loc), "magnet:") {
			return nil, loc, res.Cookies(), nil
		}
	}
	if res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone {
		return nil, "", res.Cookies(), fmt.Errorf("torrent download returned HTTP %d: %w", res.StatusCode, ErrReleaseUnavailable)
	}
	if res.StatusCode != http.StatusOK {
		return nil, "", res.Cookies(), fmt.Errorf("torrent download returned HTTP %d", res.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	if err != nil {
		return nil, "", res.Cookies(), err
	}
	if len(raw) > maxResponseBytes {
		return nil, "", res.Cookies(), errors.New("torrent payload is too large")
	}
	trimmed := strings.TrimSpace(string(raw))
	if len(trimmed) < 16384 && strings.HasPrefix(strings.ToLower(trimmed), "magnet:") {
		return nil, trimmed, res.Cookies(), nil
	}
	return raw, "", res.Cookies(), nil
}

func parseBaseURL(def *Definition, cfg map[string]any) (*url.URL, error) {
	raw, _ := cfg["baseUrl"].(string)
	if raw == "" {
		raw = def.PrimaryLink()
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return nil, errors.New("invalid tracker address")
	}
	return u, nil
}

func resolveURL(base *url.URL, raw string) (*url.URL, error) {
	// Cardigann path templates can interpolate keywords directly into paths or queries.
	raw = strings.ReplaceAll(strings.TrimSpace(raw), " ", "%20")
	u, err := base.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return nil, errors.New("invalid tracker URL")
	}
	return u, nil
}

func resolveAllowed(base *url.URL, raw string, allowed map[string]bool) (*url.URL, error) {
	u, err := resolveURL(base, raw)
	if err != nil {
		return nil, err
	}
	if !hostAllowed(u.Hostname(), allowed) {
		return nil, fmt.Errorf("tracker redirected outside allowed hosts (%s)", u.Hostname())
	}
	return u, nil
}

func parseCookieHeader(raw string) []*http.Cookie {
	var cookies []*http.Cookie
	for _, part := range strings.Split(raw, ";") {
		part = strings.TrimSpace(part)
		name, val, ok := strings.Cut(part, "=")
		name = strings.TrimSpace(name)
		if !ok || name == "" {
			continue
		}
		cookies = append(cookies, &http.Cookie{Name: name, Value: strings.TrimSpace(val), Path: "/"})
	}
	return cookies
}

func applyInputs(values url.Values, inputs OrderedMap, data TemplateData) error {
	for _, kv := range inputs {
		if kv.Key == "$raw" {
			continue
		}
		val, err := RenderTemplate(kv.Value, data)
		if err != nil {
			return err
		}
		values.Set(kv.Key, val)
	}
	return nil
}

func mergeOrderedMaps(base, override OrderedMap) OrderedMap {
	if len(override) == 0 {
		return base
	}
	out := make(OrderedMap, 0, len(base)+len(override))
	seen := map[string]int{}
	for _, kv := range base {
		seen[kv.Key] = len(out)
		out = append(out, kv)
	}
	for _, kv := range override {
		if idx, ok := seen[kv.Key]; ok && kv.Key != "$raw" {
			out[idx] = kv
		} else {
			out = append(out, kv)
		}
	}
	return out
}

func buildInputs(inputs OrderedMap, data TemplateData, allowEmpty bool) (string, error) {
	var parts []string
	for _, kv := range inputs {
		rendered, err := RenderTemplate(kv.Value, data)
		if err != nil {
			return "", err
		}
		if kv.Key == "$raw" {
			raw := strings.Trim(rendered, "&")
			if raw != "" {
				parts = append(parts, raw)
			}
			continue
		}
		if rendered == "" && !allowEmpty {
			continue
		}
		parts = append(parts, url.QueryEscape(kv.Key)+"="+url.QueryEscape(rendered))
	}
	return strings.Join(parts, "&"), nil
}

func mergeHeaders(base, extra map[string]Strings) map[string]Strings {
	out := make(map[string]Strings, len(base)+len(extra))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

func checkErrors(body []byte, blocks []ErrorBlock, data TemplateData) error {
	if len(blocks) == 0 {
		return nil
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return nil
	}
	for _, blk := range blocks {
		if blk.Selector == "" {
			continue
		}
		matched := doc.Find(cleanSelector(blk.Selector))
		if matched.Length() == 0 {
			continue
		}
		if blk.Message != nil {
			if msg, ok := extractHTMLField(doc.Selection, *blk.Message, data); ok && strings.TrimSpace(msg) != "" {
				return errors.New(strings.TrimSpace(msg))
			}
		}
		if text := strings.TrimSpace(matched.First().Text()); text != "" && len(text) < 240 {
			return errors.New(text)
		}
		return errors.New("tracker rejected these settings; check the site address, credentials and required fields")
	}
	return nil
}

func checkLoginRedirect(body []byte, blocks []ErrorBlock, data TemplateData) bool {
	return checkErrors(body, blocks, data) != nil
}

func looksLikeJSON(body []byte) bool {
	trimmed := bytes.TrimSpace(body)
	return len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[')
}

func matchesRowFilters(title, query string, filters []Filter) bool {
	for _, flt := range filters {
		if flt.Name == "andmatch" {
			minMatch := 0
			if len(flt.Args) > 0 {
				minMatch, _ = strconv.Atoi(strings.TrimSpace(flt.Args[0]))
			}
			if !MatchesAndMatch(title, query, minMatch) {
				return false
			}
		}
	}
	return true
}

func resultFromRow(def *Definition, base *url.URL, row map[string]string) (Result, bool) {
	title := strings.TrimSpace(row["title"])
	if title == "" {
		return Result{}, false
	}
	download := strings.TrimSpace(row["download"])
	details := strings.TrimSpace(row["details"])
	magnet := strings.TrimSpace(row["magnet"])
	infoHash := strings.ToLower(strings.TrimSpace(row["infohash"]))
	if !validHexHash(infoHash) {
		infoHash = ""
	}
	if strings.HasPrefix(strings.ToLower(download), "magnet:") {
		if magnet == "" {
			magnet = download
		}
		download = ""
	}
	needsResolve := false
	link := download
	needsScrape := def.Download != nil && (len(def.Download.Selectors) > 0 || def.Download.InfoHash != nil)
	if link == "" && needsScrape && details != "" {
		link = details
		needsResolve = true
	} else if link != "" && needsScrape {
		needsResolve = true
	}
	if link != "" {
		if resolved, err := base.Parse(link); err == nil {
			link = resolved.String()
		}
	}
	if link == "" && magnet == "" && infoHash == "" {
		return Result{}, false
	}
	guid := firstNonEmpty(details, link, magnet, infoHash, title)
	var published time.Time
	if rawDate := strings.TrimSpace(row["date"]); rawDate != "" {
		if t, err := time.Parse(time.RFC3339, rawDate); err == nil {
			published = t
		} else if t, ok := parseFuzzyTime(rawDate, time.Now().UTC()); ok {
			published = t
		}
	}
	return Result{
		GUID:                 guid,
		Title:                title,
		Link:                 link,
		Magnet:               magnet,
		InfoHash:             infoHash,
		Size:                 ParseSize(row["size"]),
		Seeders:              ParseIntField(row["seeders"]),
		Leechers:             ParseIntField(row["leechers"]),
		Category:             def.CategoryLabel(row["category"]),
		Published:            published,
		Private:              def.IsPrivate(),
		NeedsDownloadResolve: needsResolve,
	}, true
}

func validHexHash(s string) bool {
	if len(s) != 40 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
