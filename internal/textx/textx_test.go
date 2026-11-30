package textx

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
)

func TestRedact(t *testing.T) {
	in := "Josemar Pereira — someone@mail.com — +31 612 345 678 — Date of birth: 01/02/1990 — Rotterdam"
	out := Redact(in, "Josemar Pereira")
	for _, bad := range []string{"mail.com", "612", "1990", "Josemar"} {
		if strings.Contains(out, bad) {
			t.Fatalf("leak %q in %q", bad, out)
		}
	}
	if !strings.Contains(out, "Rotterdam") {
		t.Fatal("city removed")
	}
}

func TestSecrets(t *testing.T) {
	code := "DB_PASSWORD=supersecret123\nconst key = \"sk-ant-abcdefghijklmnopqrstuvwxyz123\"\nmysql://root:pw123@db:3306/app\nfunc main() {}"
	out, n := RedactSecrets(code)
	if n < 3 || strings.Contains(out, "supersecret") || strings.Contains(out, "sk-ant") || strings.Contains(out, "pw123") {
		t.Fatalf("secrets left (%d): %s", n, out)
	}
	if !strings.Contains(out, "func main") {
		t.Fatal("code removed")
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range map[string]string{"app/.env": "APP_KEY=base64:xyz", "README.md": "# Demo", "src/main.go": "package main\nvar token = \"ghp_abcdefghijklmnopqrstuvwxyz0123456789\"", "node_modules/x/index.js": "x"} {
		w, _ := zw.Create(name)
		w.Write([]byte(body))
	}
	zw.Close()
	d, err := DigestZip(buf.Bytes(), 50000)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(d.Excerpts, "APP_KEY") || strings.Contains(d.Excerpts, "ghp_") || strings.Contains(d.Tree, "node_modules") || len(d.SkippedSecrets) != 1 {
		t.Fatalf("digest leaked: %+v", d)
	}
}

func TestDocx(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("word/document.xml")
	w.Write([]byte(`<w:document xmlns:w="x"><w:body><w:p><w:r><w:t>Hello</w:t></w:r></w:p><w:p><w:r><w:t>World</w:t></w:r></w:p></w:body></w:document>`))
	zw.Close()
	s, err := FromFile("cv.docx", buf.Bytes())
	if err != nil || !strings.Contains(s, "Hello\nWorld") {
		t.Fatalf("%q %v", s, err)
	}
}
