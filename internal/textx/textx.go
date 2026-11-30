// Package textx converts documents to plain text, redacts personal data
// before anything is sent to an LLM, and scans code for secrets.
package textx

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// FromFile converts an uploaded file to text based on its extension.
func FromFile(name string, data []byte) (string, error) {
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".html", ".htm":
		return HTMLToText(string(data)), nil
	case ".pdf":
		return pdfText(data)
	case ".docx":
		return docxText(data)
	case ".txt", ".md", ".markdown", ".text", ".rtf", ".csv", ".json":
		return string(data), nil
	case ".odt":
		return odtText(data)
	}
	if looksText(data) {
		return string(data), nil
	}
	return "", fmt.Errorf("formato %s não suportado: use HTML, PDF, DOCX, ODT, TXT ou MD", ext)
}

func looksText(b []byte) bool {
	if len(b) > 4096 {
		b = b[:4096]
	}
	return !bytes.Contains(b, []byte{0})
}

func pdfText(data []byte) (string, error) {
	if _, err := exec.LookPath("pdftotext"); err != nil {
		return "", errors.New("pdftotext não está instalado (vem no Dev Container); converta o PDF em texto ou use outro formato")
	}
	dir, err := os.MkdirTemp("", "veritas-pdf")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	in := filepath.Join(dir, "in.pdf")
	if err := os.WriteFile(in, data, 0o600); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "pdftotext", "-layout", "-enc", "UTF-8", in, "-").Output()
	if err != nil {
		return "", fmt.Errorf("pdftotext: %w", err)
	}
	s := string(out)
	if strings.TrimSpace(s) == "" {
		return "", errors.New("o PDF parece ser uma imagem digitalizada (sem texto). Exporte-o com texto ou use outro formato")
	}
	return s, nil
}

func zipXMLText(data []byte, file string, para string) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", err
	}
	for _, f := range zr.File {
		if f.Name != file {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return "", err
		}
		defer rc.Close()
		dec := xml.NewDecoder(io.LimitReader(rc, 20<<20))
		var b strings.Builder
		for {
			tok, err := dec.Token()
			if err == io.EOF {
				break
			}
			if err != nil {
				return b.String(), nil
			}
			switch t := tok.(type) {
			case xml.CharData:
				b.Write(t)
			case xml.EndElement:
				if t.Name.Local == para {
					b.WriteString("\n")
				}
			case xml.StartElement:
				if t.Name.Local == "tab" {
					b.WriteString("\t")
				}
				if t.Name.Local == "br" || t.Name.Local == "line-break" {
					b.WriteString("\n")
				}
			}
		}
		return b.String(), nil
	}
	return "", fmt.Errorf("%s não encontrado no ficheiro", file)
}

func docxText(data []byte) (string, error) { return zipXMLText(data, "word/document.xml", "p") }
func odtText(data []byte) (string, error)  { return zipXMLText(data, "content.xml", "p") }

var (
	scriptRe  = regexp.MustCompile(`(?is)<(script|style|noscript|svg|head)[^>]*>.*?</(script|style|noscript|svg|head)>`)
	commentRe = regexp.MustCompile(`(?s)<!--.*?-->`)
	blockRe   = regexp.MustCompile(`(?i)</?(p|div|section|article|li|ul|ol|h[1-6]|br|tr|td|th|header|footer|aside|nav|main|table|blockquote|pre|dd|dt)[^>]*>`)
	hrefRe    = regexp.MustCompile(`(?i)<a[^>]+href="([^"#][^"]*)"[^>]*>`)
	tagRe     = regexp.MustCompile(`(?s)<[^>]+>`)
	spaceRe   = regexp.MustCompile(`[ \t\x{00a0}]+`)
	nlRe      = regexp.MustCompile(`\n\s*\n+`)
)

// HTMLToText strips tags while keeping structure and link targets.
func HTMLToText(s string) string {
	if m := regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`).FindStringSubmatch(s); m != nil {
		s = "TITLE: " + m[1] + "\n" + s
	}
	s = scriptRe.ReplaceAllString(s, " ")
	s = commentRe.ReplaceAllString(s, " ")
	s = hrefRe.ReplaceAllStringFunc(s, func(t string) string {
		m := hrefRe.FindStringSubmatch(t)
		u := m[1]
		if strings.HasPrefix(u, "mailto:") || strings.HasPrefix(u, "tel:") || strings.HasPrefix(u, "http") {
			return " [" + u + "] "
		}
		return " "
	})
	s = blockRe.ReplaceAllString(s, "\n")
	s = tagRe.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	s = spaceRe.ReplaceAllString(s, " ")
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	s = strings.Join(lines, "\n")
	s = nlRe.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}

// FetchURL downloads a page and returns its text.
func FetchURL(ctx context.Context, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Veritas local tool)")
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 3<<20))
	if strings.Contains(resp.Header.Get("Content-Type"), "html") || bytes.Contains(bytes.ToLower(b[:min(len(b), 2000)]), []byte("<html")) {
		return HTMLToText(string(b)), nil
	}
	return string(b), nil
}

// ---------- Redaction ----------

var (
	emailRe  = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	phoneRe  = regexp.MustCompile(`(?:\+|00)\d[\d\s().\-]{7,}\d|\b0\d[\d\s\-]{7,}\d\b`)
	mailtoRe = regexp.MustCompile(`\[(mailto|tel):[^\]]*\]`)
	dobRe    = regexp.MustCompile(`(?i)\b(date of birth|data de nascimento|geboortedatum|born( on)?|nascid[oa] em|DOB|d\.o\.b\.)\b[:\s]*(\d{1,4}[./\-]\d{1,2}[./\-]\d{2,4}|\d{1,2}\.? (de )?\p{L}+\.?( de)? \d{4})`)
)

// Redact removes contact data and the given literal strings (name etc.)
// and returns the cleaned text.
func Redact(s string, literals ...string) string {
	s = mailtoRe.ReplaceAllString(s, "")
	s = emailRe.ReplaceAllString(s, "[EMAIL]")
	s = phoneRe.ReplaceAllString(s, "[PHONE]")
	s = dobRe.ReplaceAllString(s, "[DATE_OF_BIRTH_REMOVED]")
	sort.Slice(literals, func(i, j int) bool { return len(literals[i]) > len(literals[j]) })
	for _, l := range literals {
		l = strings.TrimSpace(l)
		if len(l) < 3 {
			continue
		}
		s = replaceFold(s, l, "[CANDIDATE]")
	}
	return s
}

func replaceFold(s, old, repl string) string {
	re := regexp.MustCompile(`(?i)` + regexp.QuoteMeta(old))
	return re.ReplaceAllString(s, repl)
}

// ---------- Secret scanning for code ----------

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`AKIA[0-9A-Z]{16}`),
	regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----`),
	regexp.MustCompile(`sk-[A-Za-z0-9_\-]{20,}`),
	regexp.MustCompile(`sk-ant-[A-Za-z0-9_\-]{20,}`),
	regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{30,}`),
	regexp.MustCompile(`AIza[0-9A-Za-z_\-]{30,}`),
	regexp.MustCompile(`xox[abprs]-[A-Za-z0-9\-]{10,}`),
	regexp.MustCompile(`eyJ[A-Za-z0-9_\-]{10,}\.[A-Za-z0-9_\-]{10,}\.[A-Za-z0-9_\-]{10,}`),
	regexp.MustCompile(`(?i)(api[_\-]?key|secret|token|passwd|password|pwd|auth|client[_\-]?secret|access[_\-]?key)["']?\s*[:=]\s*["']?[^\s"',;]{6,}`),
	regexp.MustCompile(`(?i)(mysql|postgres|postgresql|mongodb(\+srv)?|redis|amqp)://[^\s"']+:[^\s"'@]+@[^\s"']+`),
}

// RedactSecrets replaces anything that looks like a credential.
func RedactSecrets(s string) (string, int) {
	n := 0
	for _, re := range secretPatterns {
		s = re.ReplaceAllStringFunc(s, func(string) string { n++; return "[SECRET_REMOVED]" })
	}
	return s, n
}

var skipDirs = map[string]bool{".git": true, "node_modules": true, "vendor": true, "dist": true, "build": true, ".next": true, ".nuxt": true, "storage": true, "bin": true, "obj": true, ".venv": true, "venv": true, "__pycache__": true, "target": true, ".idea": true, ".vscode": true, "coverage": true, "public/build": true}

var secretFileRe = regexp.MustCompile(`(?i)(^\.env|\.pem$|\.key$|\.p12$|\.pfx$|^id_rsa|^id_ed25519|credentials|secrets?\.(json|ya?ml|php|js|ts)$|\.keystore$|\.jks$)`)

var priorityFiles = []string{"readme", "package.json", "composer.json", "go.mod", "cargo.toml", "pyproject.toml", "requirements.txt", "docker-compose", "dockerfile", "routes", "config/app", "next.config", "nuxt.config", "vite.config", "tsconfig", "schema.prisma", "artisan"}

var codeExt = map[string]bool{".go": true, ".php": true, ".js": true, ".ts": true, ".tsx": true, ".jsx": true, ".vue": true, ".py": true, ".rb": true, ".java": true, ".kt": true, ".cs": true, ".rs": true, ".swift": true, ".dart": true, ".sql": true, ".prisma": true, ".yml": true, ".yaml": true, ".toml": true, ".md": true, ".json": true, ".blade.php": true, ".html": true, ".svelte": true}

// CodeDigest is what gets analysed from a code base.
type CodeDigest struct {
	Tree           string
	Excerpts       string
	FilesScanned   int
	SecretsRemoved int
	SkippedSecrets []string
}

type srcFile struct {
	path string
	data []byte
}

// DigestZip builds a digest from a ZIP archive.
func DigestZip(data []byte, budget int) (CodeDigest, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return CodeDigest{}, err
	}
	var files []srcFile
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || f.UncompressedSize64 > 400_000 {
			continue
		}
		if skipPath(f.Name) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(rc, 400_000))
		rc.Close()
		files = append(files, srcFile{f.Name, b})
	}
	return digest(files, budget), nil
}

// DigestDir builds a digest from a local folder.
func DigestDir(root string, budget int) (CodeDigest, error) {
	var files []srcFile
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		if d.IsDir() {
			if skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if skipPath(rel) {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() > 400_000 {
			return nil
		}
		b, err := os.ReadFile(p)
		if err == nil {
			files = append(files, srcFile{rel, b})
		}
		if len(files) > 5000 {
			return errors.New("stop")
		}
		return nil
	})
	if err != nil && err.Error() != "stop" {
		return CodeDigest{}, err
	}
	return digest(files, budget), nil
}

func skipPath(p string) bool {
	p = filepath.ToSlash(p)
	for _, part := range strings.Split(p, "/") {
		if skipDirs[part] {
			return true
		}
	}
	return false
}

func digest(files []srcFile, budget int) CodeDigest {
	var d CodeDigest
	sort.Slice(files, func(i, j int) bool { return files[i].path < files[j].path })
	var tree strings.Builder
	var keep []srcFile
	for _, f := range files {
		base := filepath.Base(f.path)
		if secretFileRe.MatchString(base) {
			d.SkippedSecrets = append(d.SkippedSecrets, f.path)
			continue
		}
		if !looksText(f.data) {
			continue
		}
		d.FilesScanned++
		if d.FilesScanned <= 600 {
			fmt.Fprintf(&tree, "%s (%d B)\n", f.path, len(f.data))
		}
		keep = append(keep, f)
	}
	rank := func(p string) int {
		lp := strings.ToLower(p)
		for i, k := range priorityFiles {
			if strings.Contains(lp, k) {
				return i
			}
		}
		ext := strings.ToLower(filepath.Ext(p))
		if codeExt[ext] {
			return 100 + strings.Count(p, "/")
		}
		return 1000
	}
	sort.SliceStable(keep, func(i, j int) bool { return rank(keep[i].path) < rank(keep[j].path) })
	var ex strings.Builder
	used := 0
	for _, f := range keep {
		if rank(f.path) >= 1000 {
			continue
		}
		chunk := string(f.data)
		if len(chunk) > 6000 {
			chunk = chunk[:6000] + "\n…(truncated)"
		}
		clean, n := RedactSecrets(chunk)
		d.SecretsRemoved += n
		clean = Redact(clean)
		block := "\n=== " + f.path + " ===\n" + clean + "\n"
		if used+len(block) > budget {
			break
		}
		used += len(block)
		ex.WriteString(block)
	}
	d.Tree = tree.String()
	d.Excerpts = ex.String()
	return d
}

// Truncate cuts s to n runes.
func Truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
