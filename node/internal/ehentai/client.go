package ehentai

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Archive-At-Home/archive-at-home/node/internal/database"
)

const (
	BaseURL   = "https://e-hentai.org"
	ExBaseURL = "https://exhentai.org"

	// Credit to GP conversion rate
	CreditsToGPRatio = 3.4

	// HTTP timeout
	HTTPTimeout = 30 * time.Second
)

var (
	balancePattern       = regexp.MustCompile(`([\d,]+)\s+GP.*?([\d,]+)\s+Credits`)
	costPattern          = regexp.MustCompile(`<strong>(.*?)</strong>`)
	numberPattern        = regexp.MustCompile(`[\d,]+`)
	estimatedSizePattern = regexp.MustCompile(`Estimated\s*Size:.*?<strong>(.*?)</strong>`)
	redirectURLPattern   = regexp.MustCompile(`document\.location = "(.*?)";`)
	homeGalleryPattern   = regexp.MustCompile(regexp.QuoteMeta(BaseURL) + `/g/(\d+)/([0-9a-f]{10})`)
	cookiePairPattern    = regexp.MustCompile(`(?i)\b(ipb_member_id|ipb_pass_hash|igneous)\s*=\s*"?([^";\s\r\n,]+)"?`)
	cookieTabPattern     = regexp.MustCompile(`(?im)\b(ipb_member_id|ipb_pass_hash|igneous)\t([^\t\r\n]+)`)

	exURL, _ = url.Parse(ExBaseURL)

	ErrIgneousRevoked       = fmt.Errorf("exhentai igneous cookie has become 'mystery' — access revoked")
	ErrCopyrightRestriction = fmt.Errorf("gallery unavailable due to copyright restrictions")
)

// Client handles EHentai API calls
type Client struct {
	baseURL    string
	jar        *cookiejar.Jar
	transport  *http.Transport
	httpClient *http.Client
	db         *database.DB

	// Node status
	mu            sync.RWMutex
	haveFreeQuota bool
	gpBalance     int
	maxGPCost     int

	// Test gallery for status checking
	testGID   string
	testToken string
}

// NewClient creates a new EHentai client, auto-detecting the correct base URL.
//
// Detection flow:
//  1. HEAD e-hentai.org/home.php with ipb_member_id + ipb_pass_hash; if "star"
//     cookie is present, use e-hentai.org.
//  2. HEAD exhentai.org with the same two cookies; if "igneous" is present and
//     not "mystery", use exhentai.org.
//  3. If igneous is "mystery" or absent, check whether the cookie string already
//     contains an igneous value. If not, return an error.
//  4. HEAD exhentai.org with all three cookies; if the resulting igneous
//     becomes "mystery", return an error.
//  5. Otherwise use exhentai.org.
//
// During normal operation on exhentai, if igneous turns into "mystery"
// ErrIgneousRevoked is returned through doRequest. The caller should
// trigger a graceful shutdown when this error is received — re-acquiring igneous has
// already been tried (or the value was manually configured).
// BuildHTTPTransport builds an *http.Transport configured with an optional E-Hentai proxy.
// Supports http://, https://, socks5://, and socks5h:// (normalized to Go's socks5:// which resolves DNS remotely).
func BuildHTTPTransport(rawProxy string) (*http.Transport, string, error) {
	base, ok := http.DefaultTransport.(*http.Transport)
	var tr *http.Transport
	if ok && base != nil {
		tr = base.Clone()
	} else {
		tr = &http.Transport{Proxy: http.ProxyFromEnvironment}
	}

	cleaned := strings.TrimSpace(rawProxy)
	if cleaned == "" {
		return tr, "", nil
	}

	parsed, err := url.Parse(cleaned)
	if err != nil || parsed.Host == "" {
		return nil, "", fmt.Errorf("invalid ehentai proxy URL: %q", cleaned)
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https", "socks5":
		parsed.Scheme = strings.ToLower(parsed.Scheme)
	case "socks5h":
		// Go's stdlib net/http SOCKS5 dialer already delegates hostname resolution to the SOCKS5 server.
		parsed.Scheme = "socks5"
	default:
		return nil, "", fmt.Errorf("unsupported ehentai proxy scheme %q (use http, https, socks5, or socks5h)", parsed.Scheme)
	}

	tr.Proxy = http.ProxyURL(parsed)
	return tr, parsed.Redacted(), nil
}

// NewClient creates a new EHentai client without an explicit proxy (falls back to environment proxy if set).
func NewClient(cookieStr string, maxGPCost int, db *database.DB) (*Client, error) {
	return NewClientWithProxy(cookieStr, maxGPCost, "", db)
}

// ExtractAuthCookies tolerantly extracts ipb_member_id, ipb_pass_hash, and optional igneous
// from any common browser/extension cookie format:
//   - Standard or full browser Cookie string (including Cookie: prefix, cf_clearance, star, hath_perks, newlines)
//   - Cookie-Editor / EditThisCookie JSON array: [{"name":"ipb_member_id","value":"..."}]
//   - Flat JSON object: {"ipb_member_id":"...","ipb_pass_hash":"..."}
//   - Netscape cookies.txt / DevTools tab-separated lines
func ExtractAuthCookies(raw string) (memberID, passHash, igneous string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", ""
	}

	assign := func(name, val string) {
		k := strings.ToLower(strings.TrimSpace(name))
		v := strings.Trim(strings.TrimSpace(val), `"'`)
		if v == "" {
			return
		}
		switch k {
		case "ipb_member_id":
			if memberID == "" {
				memberID = v
			}
		case "ipb_pass_hash":
			if passHash == "" {
				passHash = v
			}
		case "igneous":
			if igneous == "" && !strings.EqualFold(v, "mystery") {
				igneous = v
			}
		}
	}

	// 1. JSON array (Cookie-Editor) or flat JSON object
	if strings.HasPrefix(trimmed, "[") {
		var items []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		}
		if err := json.Unmarshal([]byte(trimmed), &items); err == nil {
			for _, it := range items {
				assign(it.Name, it.Value)
			}
		}
	} else if strings.HasPrefix(trimmed, "{") {
		var obj map[string]any
		if err := json.Unmarshal([]byte(trimmed), &obj); err == nil {
			for k, v := range obj {
				if s, ok := v.(string); ok {
					assign(k, s)
				} else if f, ok := v.(float64); ok {
					assign(k, strconv.FormatInt(int64(f), 10))
				}
			}
		}
	}

	// 2. Standard RFC 6265 Cookie header (strip optional "Cookie:" prefix and normalize newlines)
	if memberID == "" || passHash == "" {
		cleaned := strings.TrimSpace(trimmed)
		if len(cleaned) >= 7 && strings.EqualFold(cleaned[:7], "cookie:") {
			cleaned = strings.TrimSpace(cleaned[7:])
		}
		singleLine := strings.NewReplacer("\r\n", "; ", "\n", "; ", "\r", "; ").Replace(cleaned)
		if parsed, err := http.ParseCookie(singleLine); err == nil {
			for _, c := range parsed {
				assign(c.Name, c.Value)
			}
		}
	}

	// 3. Tolerant key=value regex fallback (ignores invalid characters in unrelated cookies like cf_clearance/hath_perks)
	if memberID == "" || passHash == "" || igneous == "" {
		for _, m := range cookiePairPattern.FindAllStringSubmatch(trimmed, -1) {
			if len(m) >= 3 {
				assign(m[1], m[2])
			}
		}
	}

	// 4. Netscape cookies.txt / DevTools tab-separated fallback
	if memberID == "" || passHash == "" || igneous == "" {
		for _, m := range cookieTabPattern.FindAllStringSubmatch(trimmed, -1) {
			if len(m) >= 3 {
				assign(m[1], m[2])
			}
		}
	}

	return memberID, passHash, igneous
}

// NewClientWithProxy creates a new EHentai client with an optional dedicated proxy URL for E-Hentai/ExHentai.
func NewClientWithProxy(cookieStr string, maxGPCost int, proxyURL string, db *database.DB) (*Client, error) {
	memberID, passHash, configIgneous := ExtractAuthCookies(cookieStr)

	if memberID == "" || passHash == "" {
		return nil, fmt.Errorf("cookie must contain ipb_member_id and ipb_pass_hash")
	}

	transport, redactedProxy, err := BuildHTTPTransport(proxyURL)
	if err != nil {
		return nil, err
	}
	if redactedProxy != "" {
		log.Printf("E-Hentai proxy enabled: %s", redactedProxy)
	}

	baseURL, jar, err := detectBaseURL(memberID, passHash, configIgneous, transport)
	if err != nil {
		return nil, err
	}

	c := &Client{
		baseURL:   baseURL,
		jar:       jar,
		transport: transport,
		httpClient: &http.Client{
			Jar:       jar,
			Transport: transport,
			Timeout:   HTTPTimeout,
		},
		db:        db,
		maxGPCost: maxGPCost,
	}

	if err := c.initTestGallery(); err != nil {
		return nil, fmt.Errorf("init test gallery failed: %w", err)
	}

	return c, nil
}

// NewPublicHTTPClient returns a cookie-free HTTP client that shares the node's E-Hentai proxy transport.
func (c *Client) NewPublicHTTPClient(timeout time.Duration) *http.Client {
	c.mu.RLock()
	tr := c.transport
	c.mu.RUnlock()
	return &http.Client{
		Transport: tr,
		Timeout:   timeout,
	}
}

func detectBaseURL(memberID, passHash, configIgneous string, transport *http.Transport) (string, *cookiejar.Jar, error) {
	eURL, _ := url.Parse(BaseURL)
	homeURL := BaseURL + "/home.php"

	authCookies := []*http.Cookie{
		{Name: "ipb_member_id", Value: memberID},
		{Name: "ipb_pass_hash", Value: passHash},
	}

	// Step 1: try e-hentai.org — star cookie indicates donor access
	if jar := probe(eURL, homeURL, "star", authCookies, transport); jar != nil {
		log.Print("detected e-hentai.org (star cookie found)")
		return BaseURL, jar, nil
	}

	// Step 2: try exhentai.org with only ipb_member_id + ipb_pass_hash
	if jar := probe(exURL, ExBaseURL, "igneous", authCookies, transport); jar != nil {
		log.Print("detected exhentai.org (igneous acquired automatically)")
		// exhentai.org doesn't expose balance; RefreshStatus hits e-hentai.org
		jar.SetCookies(eURL, authCookies)
		return ExBaseURL, jar, nil
	}

	// Step 3: auto-detection failed — check for manually configured igneous
	if configIgneous == "" {
		return "", nil, fmt.Errorf("exhentai access requires an igneous cookie but none was found in the cookie config")
	}

	// Step 4: retry exhentai with the manually configured igneous
	allCookies := append(authCookies, &http.Cookie{Name: "igneous", Value: configIgneous})
	jar := probe(exURL, ExBaseURL, "igneous", allCookies, transport)
	if jar == nil {
		return "", nil, fmt.Errorf("the igneous cookie provided in the config is invalid (exhentai returned 'mystery')")
	}
	log.Print("detected exhentai.org (using configured igneous)")
	jar.SetCookies(eURL, authCookies) // same reason as Step 2
	return ExBaseURL, jar, nil
}

// probe sends a HEAD request to headURL with the given cookies. If the
// response contains a cookie named checkName with a non-empty, non-"mystery"
// value, it returns the temp jar (which holds all cookies from the probe).
// On failure returns nil.
func probe(jarURL *url.URL, headURL, checkName string, cookies []*http.Cookie, transport *http.Transport) *cookiejar.Jar {
	tempJar, _ := cookiejar.New(nil)
	tempJar.SetCookies(jarURL, cookies)

	client := &http.Client{Jar: tempJar, Transport: transport, Timeout: HTTPTimeout}
	resp, err := client.Head(headURL)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()

	for _, c := range tempJar.Cookies(jarURL) {
		if c.Name == checkName && c.Value != "" && c.Value != "mystery" {
			return tempJar
		}
	}
	return nil
}

// doRequest performs an HTTP request with cookie authentication
func (c *Client) doRequest(method, url string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequest(method, url, body)
	if err != nil {
		return nil, err
	}
	if method == "POST" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}

	c.mu.RLock()
	httpClient := c.httpClient
	c.mu.RUnlock()

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}

	// Monitor igneous on exhentai — if it flips to "mystery" the
	// access has been revoked and cannot be recovered automatically.
	if strings.HasPrefix(url, ExBaseURL) {
		if err := c.checkIgneous(); err != nil {
			resp.Body.Close()
			return nil, err
		}
	}

	return resp, nil
}

func (c *Client) checkIgneous() error {
	c.mu.RLock()
	jar := c.jar
	c.mu.RUnlock()
	for _, ck := range jar.Cookies(exURL) {
		if ck.Name == "igneous" && ck.Value == "mystery" {
			return ErrIgneousRevoked
		}
	}
	return nil
}

// SetMaxGPCost hot-updates the daily GP cost limit (-1 for unlimited).
func (c *Client) SetMaxGPCost(maxGPCost int) {
	c.mu.Lock()
	c.maxGPCost = maxGPCost
	c.mu.Unlock()
}

// GetMaxGPCost returns the current daily GP cost limit.
func (c *Client) GetMaxGPCost() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.maxGPCost
}

// UpdateCookie validates a new E-Hentai/ExHentai cookie and hot-swaps the client session if valid.
func (c *Client) UpdateCookie(cookieStr string) error {
	memberID, passHash, configIgneous := ExtractAuthCookies(cookieStr)
	if memberID == "" || passHash == "" {
		return fmt.Errorf("cookie must contain ipb_member_id and ipb_pass_hash")
	}

	c.mu.RLock()
	tr := c.transport
	c.mu.RUnlock()

	baseURL, jar, err := detectBaseURL(memberID, passHash, configIgneous, tr)
	if err != nil {
		return err
	}

	c.mu.Lock()
	c.baseURL = baseURL
	c.jar = jar
	c.httpClient = &http.Client{
		Jar:       jar,
		Transport: tr,
		Timeout:   HTTPTimeout,
	}
	c.mu.Unlock()
	return nil
}

func (c *Client) initTestGallery() error {
	resp, err := c.doRequest("GET", BaseURL+"/?f_cats=513&f_spf=1000", nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}

	matches := homeGalleryPattern.FindStringSubmatch(string(body))
	if len(matches) < 3 {
		return fmt.Errorf("no gallery found on homepage")
	}

	c.testGID = matches[1]
	c.testToken = matches[2]

	return nil
}

// RefreshStatus updates the node's free quota and GP balance
func (c *Client) RefreshStatus() error {
	archiveURL := fmt.Sprintf("%s/archiver.php?gid=%s&token=%s", BaseURL, c.testGID, c.testToken)

	resp, err := c.doRequest("GET", archiveURL, nil)
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()

		if err := c.initTestGallery(); err != nil {
			return fmt.Errorf("refresh test gallery on 404 failed: %w", err)
		}

		archiveURL = fmt.Sprintf("%s/archiver.php?gid=%s&token=%s", BaseURL, c.testGID, c.testToken)
		resp, err = c.doRequest("GET", archiveURL, nil)
		if err != nil {
			return err
		}
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}

	html := string(body)

	// Check if free quota is available
	haveFree := !strings.Contains(html, "GP</strong>")

	// Extract GP and Credits
	matches := balancePattern.FindStringSubmatch(html)
	hasBalanceInfo := len(matches) >= 3
	if !hasBalanceInfo {
		c.mu.Lock()
		defer c.mu.Unlock()

		c.haveFreeQuota = haveFree
		c.gpBalance = 0
		return nil
	}

	gpStr := strings.ReplaceAll(matches[1], ",", "")
	creditsStr := strings.ReplaceAll(matches[2], ",", "")

	gp, err := strconv.Atoi(gpStr)
	if err != nil {
		return fmt.Errorf("parse GP failed: %w", err)
	}
	credits, err := strconv.Atoi(creditsStr)
	if err != nil {
		return fmt.Errorf("parse credits failed: %w", err)
	}

	totalGP := gp + int(float64(credits)*CreditsToGPRatio)

	recentGPCost, err := c.db.GetRecentGPCost()
	if err != nil {
		return fmt.Errorf("load recent gp cost failed: %w", err)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.haveFreeQuota = haveFree
	c.gpBalance = c.calculateAvailableBalance(totalGP, recentGPCost)

	return nil
}

// GetStatus returns the current node status
func (c *Client) GetStatus() (haveFreeQuota bool, gpBalance int) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.haveFreeQuota, c.gpBalance
}

// calculateAvailableBalance calculates available GP balance considering daily limit
func (c *Client) calculateAvailableBalance(totalGP, recentGPCost int) int {
	// No daily limit
	if c.maxGPCost == -1 {
		return totalGP
	}

	// Calculate remaining daily budget
	remaining := max(c.maxGPCost-recentGPCost, 0)

	// Return the minimum of total GP and remaining budget
	if totalGP < remaining {
		return totalGP
	}
	return remaining
}

// GetArchiveURL requests E-Hentai to generate an archive and returns the download URL, actual GP cost, and estimated size.
// Note: This function only obtains the download link; it does NOT download the actual archive file.
func (c *Client) GetArchiveURL(gid, token string) (archiveURL string, actualGP int, sizeMiB float64, err error) {
	c.mu.RLock()
	baseURL := c.baseURL
	c.mu.RUnlock()
	archiverURL := fmt.Sprintf("%s/archiver.php?gid=%s&token=%s", baseURL, gid, token)

	// First, check the cost
	resp, err := c.doRequest("GET", archiverURL, nil)
	if err != nil {
		return "", 0, 0, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", 0, 0, err
	}

	html := string(body)

	// Extract cost
	costMatches := costPattern.FindStringSubmatch(html)
	if len(costMatches) < 2 {
		galleryURL := fmt.Sprintf("%s/g/%s/%s/", c.baseURL, gid, token)
		galleryResp, galleryErr := c.doRequest("GET", galleryURL, nil)
		if galleryErr == nil {
			galleryBody, readErr := io.ReadAll(galleryResp.Body)
			galleryResp.Body.Close()
			if readErr == nil && strings.Contains(strings.ToLower(string(galleryBody)), "copyright") {
				return "", 0, 0, ErrCopyrightRestriction
			}
		}
		return "", 0, 0, fmt.Errorf("cannot find cost info")
	}

	costText := costMatches[1]
	if costText == "Free!" {
		actualGP = 0
	} else {
		// Extract numeric cost and support comma-separated values (e.g., "1,234 GP")
		numberMatch := numberPattern.FindString(costText)
		if numberMatch != "" {
			actualGP, err = strconv.Atoi(strings.ReplaceAll(numberMatch, ",", ""))
			if err != nil {
				return "", 0, 0, fmt.Errorf("parse cost failed: %w", err)
			}
		}
	}

	// Extract Estimated Size
	sizeMatches := estimatedSizePattern.FindStringSubmatch(html)
	if len(sizeMatches) >= 2 {
		sizeStr := strings.TrimSpace(sizeMatches[1])
		if size, parseErr := database.ParseSizeToMiB(sizeStr); parseErr == nil {
			sizeMiB = size
		}
	}

	// Request archive generation
	formData := url.Values{}
	formData.Set("dltype", "org")
	formData.Set("dlcheck", "Download+Original+Archive")

	resp2, err := c.doRequest("POST", archiverURL, strings.NewReader(formData.Encode()))
	if err != nil {
		return "", 0, sizeMiB, err
	}
	defer resp2.Body.Close()

	body2, err := io.ReadAll(resp2.Body)
	if err != nil {
		return "", 0, sizeMiB, err
	}

	// Extract archive download URL from response
	urlMatches := redirectURLPattern.FindStringSubmatch(string(body2))
	if len(urlMatches) < 2 {
		return "", 0, sizeMiB, fmt.Errorf("cannot find archive download URL")
	}

	downloadedURL := urlMatches[1]
	downloadedURL = strings.TrimSuffix(downloadedURL, "?autostart=1")
	archiveURL = downloadedURL + "?start=1"

	// Invalidate sessions (cleanup)
	invalidateData := url.Values{}
	invalidateData.Set("invalidate_sessions", "1")
	cleanupResp, cleanupErr := c.doRequest("POST", archiverURL, strings.NewReader(invalidateData.Encode()))
	if cleanupErr != nil {
		log.Printf("failed to invalidate sessions: %v", cleanupErr)
	} else {
		cleanupResp.Body.Close()
	}

	return archiveURL, actualGP, sizeMiB, nil
}
