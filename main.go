package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

type MessageItem struct {
	ID      string `json:"id"`
	Sender  string `json:"sender"`
	Subject string `json:"subject"`
	OTP     string `json:"otp"`
	Body    string `json:"body"`
}

type Session struct {
	mu         sync.Mutex
	Provider   string        `json:"provider"`
	Email      string        `json:"email"`
	Token      string        `json:"-"`
	Client     *http.Client  `json:"-"`
	Messages   []MessageItem `json:"messages"`
	LatestOTP  string        `json:"latest_otp"`
	Status     string        `json:"status"`
	stopChan   chan struct{}
	generation uint64
}

var current = &Session{Status: "Initializing..."}

func main() {
	mux := http.NewServeMux()
	mux.HandleFunc("/", serveUI)
	mux.HandleFunc("/api/generate", handleGenerate)
	mux.HandleFunc("/api/refresh", handleRefresh)
	mux.HandleFunc("/api/status", handleStatus)
	mux.HandleFunc("/api/delete", handleDelete)

	ln, err := net.Listen("tcp", "127.0.0.1:4892")
	if err != nil {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			panic(err)
		}
	}

	appURL := "http://" + ln.Addr().String()
	fmt.Println("TempMail running at:", appURL)
	go openBrowser(appURL)

	server := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	if err := server.Serve(ln); err != nil && err != http.ErrServerClosed {
		panic(err)
	}
}

func newHTTPClient() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{
		Timeout: 10 * time.Second,
		Jar:     jar,
	}
}

func setBrowserHeaders(req *http.Request) {
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "application/json, text/plain, */*")
}

func handleGenerate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	current.mu.Lock()
	if current.stopChan != nil {
		close(current.stopChan)
	}
	current.Email = ""
	current.Provider = ""
	current.Token = ""
	current.Client = nil
	current.Messages = nil
	current.LatestOTP = ""
	current.Status = "Generating address..."
	stop := make(chan struct{})
	current.stopChan = stop
	current.generation++
	generation := current.generation
	current.mu.Unlock()

	email, provider, token, client, err := tryMailProvider("https://api.mail.tm")
	if err != nil {
		email, provider, token, client, err = tryMailProvider("https://api.mail.gw")
	}
	if err != nil {
		email, provider, token, client, err = tryGuerrillaMail()
	}
	if err != nil {
		email, provider, token, client, err = try1SecMail()
	}

	if err != nil {
		current.mu.Lock()
		if current.generation == generation {
			current.Status = "Network error: " + err.Error()
		}
		current.mu.Unlock()
		w.WriteHeader(http.StatusBadGateway)
		writeJSON(w, map[string]string{"error": err.Error()})
		return
	}

	current.mu.Lock()
	if current.generation != generation {
		current.mu.Unlock()
		w.WriteHeader(http.StatusConflict)
		writeJSON(w, map[string]string{"error": "generation request superseded"})
		return
	}
	current.Email = email
	current.Provider = provider
	current.Token = token
	current.Client = client
	current.Status = "Waiting for incoming emails"
	current.mu.Unlock()

	go pollLoop(stop, generation)
	writeJSON(w, map[string]string{
		"email":    email,
		"provider": provider,
		"status":   "Waiting for incoming emails",
	})
}

func tryMailProvider(baseURL string) (string, string, string, *http.Client, error) {
	client := newHTTPClient()
	req, _ := http.NewRequest("GET", baseURL+"/domains", nil)
	setBrowserHeaders(req)
	resp, err := client.Do(req)
	if err != nil {
		return "", "", "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", "", nil, fmt.Errorf("%s domains returned HTTP %d", baseURL, resp.StatusCode)
	}

	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	var doms struct {
		Members []struct {
			Domain   string `json:"domain"`
			IsActive bool   `json:"isActive"`
		} `json:"hydra:member"`
	}
	_ = json.Unmarshal(bodyBytes, &doms)

	var active []string
	for _, d := range doms.Members {
		if d.Domain != "" && d.IsActive {
			active = append(active, d.Domain)
		}
	}
	if len(active) == 0 {
		return "", "", "", nil, fmt.Errorf("no domains on %s", baseURL)
	}

	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	domain := active[rng.Intn(len(active))]
	email := fmt.Sprintf("u%d@%s", 100000+rng.Intn(899999), domain)
	pass := fmt.Sprintf("Tmp#%d!", 10000+rng.Intn(89999))
	creds, _ := json.Marshal(map[string]string{"address": email, "password": pass})

	accReq, _ := http.NewRequest("POST", baseURL+"/accounts", bytes.NewBuffer(creds))
	setBrowserHeaders(accReq)
	accReq.Header.Set("Content-Type", "application/json")
	accResp, err := client.Do(accReq)
	if err != nil {
		return "", "", "", nil, err
	}
	accResp.Body.Close()
	if accResp.StatusCode < 200 || accResp.StatusCode >= 300 {
		return "", "", "", nil, fmt.Errorf("account create status %d", accResp.StatusCode)
	}

	tokReq, _ := http.NewRequest("POST", baseURL+"/token", bytes.NewBuffer(creds))
	setBrowserHeaders(tokReq)
	tokReq.Header.Set("Content-Type", "application/json")
	tokResp, err := client.Do(tokReq)
	if err != nil {
		return "", "", "", nil, err
	}
	defer tokResp.Body.Close()
	if tokResp.StatusCode < 200 || tokResp.StatusCode >= 300 {
		return "", "", "", nil, fmt.Errorf("token request returned HTTP %d", tokResp.StatusCode)
	}

	var tok struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(tokResp.Body).Decode(&tok)
	if tok.Token == "" {
		return "", "", "", nil, fmt.Errorf("empty token")
	}

	return email, baseURL, tok.Token, client, nil
}

func tryGuerrillaMail() (string, string, string, *http.Client, error) {
	client := newHTTPClient()
	req, _ := http.NewRequest("GET", "https://api.guerrillamail.com/ajax.php?f=get_email_address&lang=en", nil)
	setBrowserHeaders(req)
	resp, err := client.Do(req)
	if err != nil {
		return "", "", "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", "", nil, fmt.Errorf("Guerrilla Mail returned HTTP %d", resp.StatusCode)
	}

	var data struct {
		EmailAddr string `json:"email_addr"`
		SidToken  string `json:"sid_token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil || data.EmailAddr == "" {
		return "", "", "", nil, fmt.Errorf("guerrilla init failed")
	}
	return data.EmailAddr, "guerrilla", data.SidToken, client, nil
}

func try1SecMail() (string, string, string, *http.Client, error) {
	client := newHTTPClient()
	req, _ := http.NewRequest("GET", "https://www.1secmail.com/api/v1/?action=genRandomMailbox&count=1", nil)
	setBrowserHeaders(req)
	resp, err := client.Do(req)
	if err != nil {
		return "", "", "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", "", nil, fmt.Errorf("1secmail returned HTTP %d", resp.StatusCode)
	}

	var list []string
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&list); err != nil || len(list) == 0 {
		return "", "", "", nil, fmt.Errorf("1secmail failed")
	}
	return list[0], "1secmail", "", client, nil
}

func handleRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	current.mu.Lock()
	generation := current.generation
	current.mu.Unlock()
	fetchMessagesOnce(generation)
	handleStatus(w, r)
}

func pollLoop(stop chan struct{}, generation uint64) {
	ticker := time.NewTicker(4 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			fetchMessagesOnce(generation)
		}
	}
}

var otpContextPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(?:verification|security|one[- ]time|login|confirmation|auth(?:entication)?|otp|passcode|access|code|pin)\s*(?:code|pin|password)?[^0-9]{0,32}([0-9]{4,8})\b`),
	regexp.MustCompile(`(?i)\b([0-9]{4,8})\b[^a-z]{0,24}(?:is your|as your|verification|security|one[- ]time|login|confirmation|auth(?:entication)?|otp|passcode|access)\s*(?:code|pin|password)?`),
}

func extractOTP(text string) string {
	text = strings.ReplaceAll(text, "\u00a0", " ")
	for _, pattern := range otpContextPatterns {
		if match := pattern.FindStringSubmatch(text); len(match) > 1 {
			return match[1]
		}
	}
	return ""
}

func setPollingStatus(generation uint64, email, status string) {
	current.mu.Lock()
	defer current.mu.Unlock()
	if current.generation == generation && current.Email == email {
		current.Status = status
	}
}

func fetchMessagesOnce(generation uint64) {
	current.mu.Lock()
	provider := current.Provider
	email := current.Email
	token := current.Token
	client := current.Client
	current.mu.Unlock()

	if email == "" || client == nil {
		return
	}

	var items []MessageItem
	switch {
	case strings.HasPrefix(provider, "https://api.mail."):
		req, _ := http.NewRequest("GET", provider+"/messages", nil)
		setBrowserHeaders(req)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := client.Do(req)
		if err != nil {
			setPollingStatus(generation, email, "Provider connection error: "+err.Error())
			return
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			resp.Body.Close()
			setPollingStatus(generation, email, fmt.Sprintf("Provider returned HTTP %d", resp.StatusCode))
			return
		}
		var msgs struct {
			Members []struct {
				ID      string `json:"id"`
				Subject string `json:"subject"`
				Intro   string `json:"intro"`
				From    struct {
					Address string `json:"address"`
				} `json:"from"`
			} `json:"hydra:member"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&msgs)
		resp.Body.Close()

		for _, m := range msgs.Members {
			bodyText := m.Intro
			fullReq, _ := http.NewRequest("GET", provider+"/messages/"+m.ID, nil)
			setBrowserHeaders(fullReq)
			fullReq.Header.Set("Authorization", "Bearer "+token)
			if fullResp, err := client.Do(fullReq); err == nil {
				var full struct {
					Text string `json:"text"`
				}
				_ = json.NewDecoder(io.LimitReader(fullResp.Body, 2<<20)).Decode(&full)
				fullResp.Body.Close()
				if full.Text != "" {
					bodyText = full.Text
				}
			}
			code := extractOTP(m.Subject + " " + bodyText)
			items = append(items, MessageItem{
				ID:      m.ID,
				Sender:  m.From.Address,
				Subject: m.Subject,
				OTP:     code,
				Body:    bodyText,
			})
		}

	case provider == "guerrilla":
		u := fmt.Sprintf("https://api.guerrillamail.com/ajax.php?f=get_email_list&offset=0&sid_token=%s", url.QueryEscape(token))
		req, _ := http.NewRequest("GET", u, nil)
		setBrowserHeaders(req)
		resp, err := client.Do(req)
		if err != nil {
			setPollingStatus(generation, email, "Provider connection error: "+err.Error())
			return
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			resp.Body.Close()
			setPollingStatus(generation, email, fmt.Sprintf("Provider returned HTTP %d", resp.StatusCode))
			return
		}
		var listResp struct {
			List []struct {
				MailID      string `json:"mail_id"`
				MailFrom    string `json:"mail_from"`
				MailSubject string `json:"mail_subject"`
				MailExcerpt string `json:"mail_excerpt"`
			} `json:"list"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&listResp)
		resp.Body.Close()

		for _, m := range listResp.List {
			if strings.Contains(m.MailFrom, "no-reply@guerrillamail.com") {
				continue
			}
			bodyText := m.MailExcerpt
			fu := fmt.Sprintf("https://api.guerrillamail.com/ajax.php?f=fetch_email&email_id=%s&sid_token=%s", url.QueryEscape(m.MailID), url.QueryEscape(token))
			fReq, _ := http.NewRequest("GET", fu, nil)
			setBrowserHeaders(fReq)
			if fResp, err := client.Do(fReq); err == nil {
				var full struct {
					MailBody string `json:"mail_body"`
				}
				_ = json.NewDecoder(io.LimitReader(fResp.Body, 2<<20)).Decode(&full)
				fResp.Body.Close()
				if full.MailBody != "" {
					reTags := regexp.MustCompile(`<[^>]*>`)
					bodyText = strings.TrimSpace(reTags.ReplaceAllString(full.MailBody, " "))
				}
			}
			code := extractOTP(m.MailSubject + " " + bodyText)
			items = append(items, MessageItem{
				ID:      m.MailID,
				Sender:  m.MailFrom,
				Subject: m.MailSubject,
				OTP:     code,
				Body:    bodyText,
			})
		}

	case provider == "1secmail":
		parts := strings.Split(email, "@")
		if len(parts) != 2 {
			return
		}
		u := fmt.Sprintf("https://www.1secmail.com/api/v1/?action=getMessages&login=%s&domain=%s", parts[0], parts[1])
		req, _ := http.NewRequest("GET", u, nil)
		setBrowserHeaders(req)
		resp, err := client.Do(req)
		if err != nil {
			setPollingStatus(generation, email, "Provider connection error: "+err.Error())
			return
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			resp.Body.Close()
			setPollingStatus(generation, email, fmt.Sprintf("Provider returned HTTP %d", resp.StatusCode))
			return
		}
		var list []struct {
			ID      int    `json:"id"`
			From    string `json:"from"`
			Subject string `json:"subject"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&list)
		resp.Body.Close()

		for _, m := range list {
			fu := fmt.Sprintf("https://www.1secmail.com/api/v1/?action=readMessage&login=%s&domain=%s&id=%d", parts[0], parts[1], m.ID)
			fReq, _ := http.NewRequest("GET", fu, nil)
			setBrowserHeaders(fReq)
			bodyText := ""
			if fResp, err := client.Do(fReq); err == nil {
				var full struct {
					TextBody string `json:"textBody"`
				}
				_ = json.NewDecoder(io.LimitReader(fResp.Body, 2<<20)).Decode(&full)
				fResp.Body.Close()
				bodyText = full.TextBody
			}
			code := extractOTP(m.Subject + " " + bodyText)
			items = append(items, MessageItem{
				ID:      fmt.Sprintf("%d", m.ID),
				Sender:  m.From,
				Subject: m.Subject,
				OTP:     code,
				Body:    bodyText,
			})
		}
	}

	current.mu.Lock()
	if current.generation != generation || current.Email != email {
		current.mu.Unlock()
		return
	}
	current.Messages = items
	current.LatestOTP = ""
	if len(items) > 0 {
		current.Status = fmt.Sprintf("%d message(s) received", len(items))
		for _, item := range items {
			if item.OTP != "" {
				current.LatestOTP = item.OTP
				break
			}
		}
	} else {
		current.Status = "Waiting for incoming emails"
	}
	current.mu.Unlock()
}

func handleDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	current.mu.Lock()
	if current.stopChan != nil {
		close(current.stopChan)
		current.stopChan = nil
	}
	current.generation++
	current.Email = ""
	current.Provider = ""
	current.Token = ""
	current.Client = nil
	current.Messages = nil
	current.LatestOTP = ""
	current.Status = "Inbox deleted"
	current.mu.Unlock()
	writeJSON(w, map[string]string{"status": "Inbox deleted"})
}

func handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	current.mu.Lock()
	defer current.mu.Unlock()
	writeJSON(w, current)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func openBrowser(url string) {
	time.Sleep(300 * time.Millisecond)
	if runtime.GOOS == "windows" {
		_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	}
}

func serveUI(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>Disposable Email &amp; OTP</title>
<style>
  * { box-sizing:border-box; }
  body { margin:0; font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,sans-serif; background:#f4f5f7; color:#1f2937; }
  .hero {
    background:#212328;
    background-image:radial-gradient(#2c2f36 1px, transparent 1px);
    background-size:16px 16px;
    color:#fff;
    padding:36px 20px 44px;
    text-align:center;
  }
  .dashed-box { max-width:480px; margin:0 auto; border:1.5px dashed #3f434e; border-radius:12px; padding:24px 20px; background:rgba(255,255,255,0.015); }
  .dashed-title { font-size:15px; font-weight:600; margin-bottom:16px; color:#f3f4f6; }
  .input-row { display:flex; align-items:center; justify-content:center; gap:10px; }
  .email-pill { flex:1; background:#2e3138; border-radius:999px; padding:12px 18px; font-family:ui-monospace,SFMono-Regular,Menlo,monospace; font-size:14px; color:#f9fafb; display:flex; align-items:center; justify-content:space-between; min-width:0; }
  .email-text { overflow:hidden; text-overflow:ellipsis; white-space:nowrap; }
  .otp-tag { background:#10b981; color:#064e3b; font-weight:700; font-size:12px; padding:3px 9px; border-radius:999px; margin-left:8px; cursor:pointer; flex-shrink:0; }
  .copy-circle { width:44px; height:44px; border-radius:50%; border:none; background:#10b981; color:#fff; display:grid; place-items:center; cursor:pointer; flex-shrink:0; transition:transform .12s, background .15s; }
  .copy-circle:hover { background:#059669; transform:scale(1.04); }
  .desc { max-width:480px; margin:16px auto 0; font-size:12px; line-height:1.6; color:#9ca3af; }

  .action-bar { background:#ffffff; padding:18px 16px; box-shadow:0 2px 10px rgba(0,0,0,0.04); display:flex; justify-content:center; gap:12px; flex-wrap:wrap; }
  .pill-btn { background:#ffffff; border:1px solid #e5e7eb; box-shadow:0 2px 6px rgba(0,0,0,0.05); border-radius:999px; padding:10px 22px; font-size:13px; font-weight:600; color:#374151; display:inline-flex; align-items:center; gap:8px; cursor:pointer; transition:all .15s; }
  .pill-btn:hover { border-color:#10b981; color:#111827; transform:translateY(-1px); }
  .pill-btn svg { width:15px; height:15px; stroke:currentColor; }

  .inbox-wrap { max-width:740px; margin:28px auto; padding:0 16px; }
  .inbox-card { background:#ffffff; border-radius:10px; overflow:hidden; box-shadow:0 4px 16px rgba(0,0,0,0.05); border:1px solid #e5e7eb; }
  .inbox-head { background:#212328; color:#f3f4f6; display:grid; grid-template-columns: 2fr 3fr 90px; padding:13px 20px; font-size:11px; font-weight:700; letter-spacing:0.6px; text-transform:uppercase; }
  .inbox-head div:last-child { text-align:right; }
  .empty-state { padding:56px 20px; text-align:center; color:#6b7280; }
  .spinner-icon { width:46px; height:46px; margin:0 auto 14px; color:#9ca3af; animation:spin 6s linear infinite; }
  @keyframes spin { 100% { transform:rotate(360deg); } }
  .empty-title { font-size:15px; font-weight:600; color:#4b5563; margin-bottom:4px; }
  .empty-sub { font-size:12px; color:#9ca3af; }

  .mail-row { display:grid; grid-template-columns: 2fr 3fr 90px; padding:14px 20px; border-bottom:1px solid #f3f4f6; align-items:center; font-size:13px; cursor:pointer; }
  .mail-row:hover { background:#f9fafb; }
  .mail-sender { font-weight:600; color:#111827; overflow:hidden; text-overflow:ellipsis; white-space:nowrap; padding-right:10px; }
  .mail-subj { color:#4b5563; overflow:hidden; text-overflow:ellipsis; white-space:nowrap; padding-right:10px; }
  .mail-view { text-align:right; color:#10b981; font-weight:600; }

  .viewer { display:none; padding:20px; background:#f9fafb; border-top:1px solid #e5e7eb; }
  .viewer-top { display:flex; justify-content:space-between; align-items:center; margin-bottom:10px; }
  .viewer-sub { font-weight:700; font-size:15px; color:#111827; }
  .viewer-body { font-size:13px; line-height:1.6; color:#374151; white-space:pre-wrap; word-break:break-word; background:#fff; padding:14px; border-radius:8px; border:1px solid #e5e7eb; }

  .toast { position:fixed; bottom:20px; right:20px; background:#212328; color:#fff; padding:10px 16px; border-radius:8px; font-size:12px; font-weight:600; opacity:0; transition:opacity .2s; pointer-events:none; }
  .toast.show { opacity:1; }
</style>
</head>
<body>

  <div class="hero">
    <div class="dashed-box">
      <div class="dashed-title">Your Temporary Email Address</div>
      <div class="input-row">
        <div class="email-pill">
          <span id="emailText" class="email-text">Loading..</span>
          <span id="otpPill" class="otp-tag" style="display:none;" onclick="copyOTP()" title="Click to copy OTP"></span>
        </div>
        <button class="copy-circle" onclick="copyEmail()" title="Copy Email Address">
          <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>
        </button>
      </div>
    </div>

    <div class="desc">
      Forget about spam, advertising mailings, hacking and attacking robots. Keep your real mailbox clean and secure with a free, disposable email address.
    </div>
  </div>

  <div class="action-bar">
    <button class="pill-btn" onclick="copyEmail()">
      <svg viewBox="0 0 24 24" fill="none" stroke-width="2"><rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>
      Copy
    </button>
    <button class="pill-btn" onclick="refreshNow()">
      <svg viewBox="0 0 24 24" fill="none" stroke-width="2"><path d="M23 4v6h-6"/><path d="M1 20v-6h6"/><path d="M3.51 9a9 9 0 0 1 14.85-3.36L23 10M1 14l4.64 4.36A9 9 0 0 0 20.49 15"/></svg>
      Refresh
    </button>
    <button class="pill-btn" onclick="generateNew()">
      <svg viewBox="0 0 24 24" fill="none" stroke-width="2"><path d="M12 20h9"/><path d="M16.5 3.5a2.12 2.12 0 0 1 3 3L7 19l-4 1 1-4Z"/></svg>
      Change
    </button>
    <button class="pill-btn" onclick="deleteInbox()">
      <svg viewBox="0 0 24 24" fill="none" stroke-width="2"><path d="M18 6 6 18"/><path d="m6 6 12 12"/></svg>
      Delete
    </button>
  </div>

  <div class="inbox-wrap">
    <div class="inbox-card">
      <div class="inbox-head">
        <div>SENDER</div>
        <div>SUBJECT</div>
        <div>VIEW</div>
      </div>

      <div id="emptyBox" class="empty-state">
        <svg class="spinner-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6">
          <path d="M21 12a9 9 0 1 1-9-9c2.52 0 4.93 1 6.74 2.74L21 8"/>
          <path d="M21 3v5h-5"/>
        </svg>
        <div class="empty-title">Your inbox is empty</div>
        <div id="statusSub" class="empty-sub">Waiting for incoming emails</div>
      </div>

      <div id="mailList"></div>

      <div id="viewer" class="viewer">
        <div class="viewer-top">
          <div id="vSub" class="viewer-sub"></div>
          <button class="pill-btn" style="padding:5px 12px;font-size:12px;" onclick="closeViewer()">Close</button>
        </div>
        <div id="vBody" class="viewer-body"></div>
      </div>
    </div>
  </div>

  <div id="toast" class="toast">Copied!</div>

<script>
  let currentEmail = '';
  let lastOTP = '';
  let cachedMessages = [];

  function showToast(msg) {
    const t = document.getElementById('toast');
    t.textContent = msg;
    t.classList.add('show');
    setTimeout(() => t.classList.remove('show'), 2000);
  }

  function copyEmail() {
    if (!currentEmail || currentEmail === 'Loading..' || currentEmail === 'No active address') return;
    navigator.clipboard?.writeText(currentEmail);
    showToast('Email copied: ' + currentEmail);
  }

  function copyOTP() {
    if (!lastOTP) return;
    navigator.clipboard?.writeText(lastOTP);
    showToast('OTP copied: ' + lastOTP);
  }

  async function generateNew() {
    document.getElementById('emailText').textContent = 'Loading..';
    document.getElementById('otpPill').style.display = 'none';
    document.getElementById('mailList').innerHTML = '';
    document.getElementById('emptyBox').style.display = 'block';
    document.getElementById('viewer').style.display = 'none';
    currentEmail = '';
    lastOTP = '';

    try {
      const res = await fetch('/api/generate', { method: 'POST' });
      const data = await res.json();
      if (!res.ok) throw new Error(data.error || 'Could not generate an address');
      if (data.email) {
        currentEmail = data.email;
        document.getElementById('emailText').textContent = data.email;
        document.getElementById('statusSub').textContent = 'Waiting for incoming emails';
      }
    } catch (e) {
      document.getElementById('emailText').textContent = 'Could not generate address';
      document.getElementById('statusSub').textContent = e.message || 'Connection error';
    }
  }

  async function deleteInbox() {
    try {
      const res = await fetch('/api/delete', { method: 'POST' });
      if (!res.ok) throw new Error('Delete failed');
      currentEmail = ''; lastOTP = ''; cachedMessages = [];
      document.getElementById('emailText').textContent = 'No active address';
      document.getElementById('otpPill').style.display = 'none';
      document.getElementById('mailList').innerHTML = '';
      document.getElementById('emptyBox').style.display = 'block';
      document.getElementById('viewer').style.display = 'none';
      document.getElementById('statusSub').textContent = 'Inbox deleted';
      showToast('Inbox deleted');
    } catch (e) { showToast(e.message || 'Could not delete inbox'); }
  }

  async function refreshNow() {
    showToast('Checking inbox...');
    try {
      const res = await fetch('/api/refresh', { method: 'POST' });
      const data = await res.json();
      if (!res.ok) throw new Error('Refresh failed');
      renderState(data);
    } catch (e) { showToast(e.message || 'Could not refresh inbox'); }
  }

  function openMail(idx) {
    const m = cachedMessages[idx];
    if (!m) return;
    document.getElementById('vSub').textContent = m.subject || '(No Subject)';
    document.getElementById('vBody').textContent = m.body || '';
    document.getElementById('viewer').style.display = 'block';
  }

  function closeViewer() {
    document.getElementById('viewer').style.display = 'none';
  }

  function renderState(d) {
    if (d.email && d.email !== currentEmail) {
      currentEmail = d.email;
      document.getElementById('emailText').textContent = d.email;
    }
    if (d.latest_otp && d.latest_otp !== lastOTP) {
      lastOTP = d.latest_otp;
      const pill = document.getElementById('otpPill');
      pill.textContent = 'OTP: ' + d.latest_otp;
      pill.style.display = 'inline-block';
      navigator.clipboard?.writeText(d.latest_otp);
      showToast('OTP auto-copied: ' + d.latest_otp);
    }
    if (d.messages && d.messages.length > 0) {
      cachedMessages = d.messages;
      document.getElementById('emptyBox').style.display = 'none';
      const listEl = document.getElementById('mailList');
      listEl.innerHTML = d.messages.map((m, i) =>
        '<div class="mail-row" onclick="openMail(' + i + ')">' +
          '<div class="mail-sender">' + escapeHtml(m.sender) + '</div>' +
          '<div class="mail-subj">' + escapeHtml(m.subject) + ' ' + (m.otp ? '<span class="otp-tag">' + escapeHtml(m.otp) + '</span>' : '') + '</div>' +
          '<div class="mail-view">View ›</div>' +
        '</div>'
      ).join('');
    }
  }

  function escapeHtml(s) {
    return (s || '').replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
  }

  generateNew();

  setInterval(async () => {
    try {
      const res = await fetch('/api/status');
      if (!res.ok) return;
      const d = await res.json();
      renderState(d);
    } catch (_) {}
  }, 2500);
</script>
</body>
</html>`)
}
