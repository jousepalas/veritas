// Package gmail implements the minimal Gmail API used by Veritas: OAuth for a
// desktop app (redirect to localhost), sending an email with attachments and
// reading alert emails from one label. Standard library only.
package gmail

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"
	"time"

	"veritas/internal/textx"
)

// Scopes requested. Use a dedicated Gmail account for job applications.
const Scopes = "https://www.googleapis.com/auth/gmail.send https://www.googleapis.com/auth/gmail.readonly"

// Token is an OAuth token.
type Token struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	Expiry       time.Time `json:"expiry"`
}

// App holds the OAuth client.
type App struct {
	ClientID     string
	ClientSecret string
}

// AuthURL returns the consent URL.
func (a App) AuthURL(redirect, state string) string {
	v := url.Values{}
	v.Set("client_id", a.ClientID)
	v.Set("redirect_uri", redirect)
	v.Set("response_type", "code")
	v.Set("scope", Scopes)
	v.Set("access_type", "offline")
	v.Set("prompt", "consent")
	v.Set("state", state)
	return "https://accounts.google.com/o/oauth2/v2/auth?" + v.Encode()
}

func (a App) token(ctx context.Context, form url.Values) (Token, error) {
	form.Set("client_id", a.ClientID)
	form.Set("client_secret", a.ClientSecret)
	req, _ := http.NewRequestWithContext(ctx, "POST", "https://oauth2.googleapis.com/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return Token{}, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return Token{}, fmt.Errorf("OAuth HTTP %d: %s", resp.StatusCode, textx.Truncate(string(b), 300))
	}
	var r struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return Token{}, err
	}
	return Token{AccessToken: r.AccessToken, RefreshToken: r.RefreshToken, Expiry: time.Now().Add(time.Duration(r.ExpiresIn-60) * time.Second)}, nil
}

// Exchange trades an auth code for a token.
func (a App) Exchange(ctx context.Context, code, redirect string) (Token, error) {
	return a.token(ctx, url.Values{"code": {code}, "redirect_uri": {redirect}, "grant_type": {"authorization_code"}})
}

// Client calls Gmail with automatic token refresh.
type Client struct {
	App     App
	Tok     Token
	OnToken func(Token)
}

func (c *Client) access(ctx context.Context) (string, error) {
	if c.Tok.AccessToken != "" && time.Now().Before(c.Tok.Expiry) {
		return c.Tok.AccessToken, nil
	}
	if c.Tok.RefreshToken == "" {
		return "", errors.New("Gmail não ligado: ligue a conta em Configurações → Email")
	}
	t, err := c.App.token(ctx, url.Values{"refresh_token": {c.Tok.RefreshToken}, "grant_type": {"refresh_token"}})
	if err != nil {
		return "", err
	}
	t.RefreshToken = c.Tok.RefreshToken
	c.Tok = t
	if c.OnToken != nil {
		c.OnToken(t)
	}
	return t.AccessToken, nil
}

func (c *Client) do(ctx context.Context, method, path string, body any, out any) error {
	tok, err := c.access(ctx)
	if err != nil {
		return err
	}
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequestWithContext(ctx, method, "https://gmail.googleapis.com/gmail/v1/users/me/"+path, rd)
	req.Header.Set("Authorization", "Bearer "+tok)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := (&http.Client{Timeout: 60 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 30<<20))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("Gmail HTTP %d: %s", resp.StatusCode, textx.Truncate(string(b), 300))
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

// Email returns the connected address.
func (c *Client) Email(ctx context.Context) (string, error) {
	var r struct {
		EmailAddress string `json:"emailAddress"`
	}
	err := c.do(ctx, "GET", "profile", nil, &r)
	return r.EmailAddress, err
}

// Attachment is a file to attach.
type Attachment struct {
	Name string
	MIME string
	Data []byte
}

// Send sends a plain-text email with attachments.
func (c *Client) Send(ctx context.Context, from, fromName, to, subject, body string, atts []Attachment) error {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	hdr := func(k, v string) { fmt.Fprintf(&buf, "%s: %s\r\n", k, v) }
	fromHdr := from
	if fromName != "" {
		fromHdr = mime.QEncoding.Encode("utf-8", fromName) + " <" + from + ">"
	}
	hdr("From", fromHdr)
	hdr("To", to)
	hdr("Subject", mime.QEncoding.Encode("utf-8", subject))
	hdr("MIME-Version", "1.0")
	hdr("Content-Type", "multipart/mixed; boundary="+w.Boundary())
	buf.WriteString("\r\n")
	part, _ := w.CreatePart(textproto.MIMEHeader{"Content-Type": {"text/plain; charset=utf-8"}, "Content-Transfer-Encoding": {"base64"}})
	part.Write([]byte(wrap64(base64.StdEncoding.EncodeToString([]byte(body)))))
	for _, a := range atts {
		h := textproto.MIMEHeader{}
		h.Set("Content-Type", a.MIME+`; name="`+a.Name+`"`)
		h.Set("Content-Disposition", `attachment; filename="`+a.Name+`"`)
		h.Set("Content-Transfer-Encoding", "base64")
		p, _ := w.CreatePart(h)
		p.Write([]byte(wrap64(base64.StdEncoding.EncodeToString(a.Data))))
	}
	w.Close()
	raw := base64.URLEncoding.EncodeToString(buf.Bytes())
	return c.do(ctx, "POST", "messages/send", map[string]string{"raw": raw}, nil)
}

func wrap64(s string) string {
	var b strings.Builder
	for len(s) > 76 {
		b.WriteString(s[:76] + "\r\n")
		s = s[76:]
	}
	b.WriteString(s)
	return b.String()
}

// Message is a received email.
type Message struct {
	ID      string
	From    string
	Subject string
	Body    string
	Date    time.Time
}

type part struct {
	MimeType string `json:"mimeType"`
	Headers  []struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	} `json:"headers"`
	Body struct {
		Data string `json:"data"`
	} `json:"body"`
	Parts []part `json:"parts"`
}

func (p part) text() (plain, html string) {
	dec := func(s string) string {
		b, err := base64.URLEncoding.DecodeString(s)
		if err != nil {
			b, _ = base64.RawURLEncoding.DecodeString(s)
		}
		return string(b)
	}
	switch {
	case strings.HasPrefix(p.MimeType, "text/plain"):
		plain = dec(p.Body.Data)
	case strings.HasPrefix(p.MimeType, "text/html"):
		html = dec(p.Body.Data)
	}
	for _, c := range p.Parts {
		pl, ht := c.text()
		if plain == "" {
			plain = pl
		}
		if html == "" {
			html = ht
		}
	}
	return
}

// LabelMessages returns messages from a label newer than N days.
func (c *Client) LabelMessages(ctx context.Context, label string, days, max int) ([]Message, error) {
	var labels struct {
		Labels []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"labels"`
	}
	if err := c.do(ctx, "GET", "labels", nil, &labels); err != nil {
		return nil, err
	}
	labelID := ""
	for _, l := range labels.Labels {
		if strings.EqualFold(l.Name, label) {
			labelID = l.ID
		}
	}
	if labelID == "" {
		return nil, fmt.Errorf("etiqueta %q não existe no Gmail: crie-a e um filtro que coloque lá os alertas de vagas", label)
	}
	var list struct {
		Messages []struct {
			ID string `json:"id"`
		} `json:"messages"`
	}
	q := url.Values{"labelIds": {labelID}, "q": {fmt.Sprintf("newer_than:%dd", days)}, "maxResults": {fmt.Sprint(max)}}
	if err := c.do(ctx, "GET", "messages?"+q.Encode(), nil, &list); err != nil {
		return nil, err
	}
	var out []Message
	for _, m := range list.Messages {
		var full struct {
			ID           string `json:"id"`
			InternalDate string `json:"internalDate"`
			Payload      part   `json:"payload"`
		}
		if err := c.do(ctx, "GET", "messages/"+m.ID+"?format=full", nil, &full); err != nil {
			continue
		}
		msg := Message{ID: full.ID}
		for _, h := range full.Payload.Headers {
			switch strings.ToLower(h.Name) {
			case "from":
				msg.From = h.Value
			case "subject":
				msg.Subject = h.Value
			}
		}
		var ms int64
		fmt.Sscan(full.InternalDate, &ms)
		msg.Date = time.UnixMilli(ms)
		plain, html := full.Payload.text()
		if html != "" {
			msg.Body = textx.HTMLToText(html)
		} else {
			msg.Body = plain
		}
		out = append(out, msg)
	}
	return out, nil
}
