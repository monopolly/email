package email

import (
	"fmt"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jhillyerd/enmime/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
)

func TestParseError(t *testing.T) {
	r, err := Parse(nil)
	if err == nil {
		// enmime разбирает пустой ввод без ошибки — главное, не nil, nil
		assert.NotNil(t, r)
		return
	}
	assert.Nil(t, r)
}

func TestParseHeaders(t *testing.T) {
	raw, err := os.ReadFile("mail/raw_error2.eml")
	require.NoError(t, err)
	r, err := Parse(raw)
	require.NoError(t, err)

	for _, x := range r.Forward {
		// Message-Id из In-Reply-To/References не адреса
		assert.NotContains(t, x.Address, "sip3.comfortel.pro")
		assert.NotContains(t, x.Address, "tickets.comfortel.pro")
	}
	require.NotNil(t, r.Date)
	assert.NotEmpty(t, r.ID)
}

func TestParse8bitHeaders(t *testing.T) {
	subj := encodeTo(t, charmap.Windows1251, "Счёт на оплату")
	body := encodeTo(t, charmap.KOI8R, "Добрый день! Высылаем счёт.")
	raw := "From: a@b.com\r\nTo: c@d.com\r\nSubject: " + subj + "\r\n" +
		"Content-Type: text/plain\r\n\r\n" + body + "\r\n"
	r, err := Parse([]byte(raw))
	require.NoError(t, err)
	assert.Equal(t, "Счёт на оплату", r.Subj)
	assert.Contains(t, r.Text, "Добрый день! Высылаем счёт.")
}

func TestRender(t *testing.T) {
	m := &Email{
		From: mail.Address{Address: "a@b.com"},
		To:   mail.Address{Address: "c@d.com"},
		Subj: "test",
		HTML: `<img src="cid:x">`,
	}
	m.AddInline("a.png", "image/png", []byte("png"))

	// без даты не паникует
	out := m.Render()
	require.NotZero(t, out.Len())

	// cid вложения совпадает с File.ID, на него можно сослаться из html
	env, err := enmime.ReadEnvelope(strings.NewReader(out.String()))
	require.NoError(t, err)
	require.Len(t, env.Inlines, 1)
	assert.Equal(t, m.Inline[0].ID, env.Inlines[0].ContentID)
}

func TestAddFilesDedupe(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.txt")
	b := filepath.Join(dir, "b.txt")
	require.NoError(t, os.WriteFile(a, []byte("same"), 0o644))
	require.NoError(t, os.WriteFile(b, []byte("same"), 0o644))

	m := New().AddFiles(a, b).AddInlines(a, b).Done()
	assert.Len(t, m.Files, 1)
	assert.Len(t, m.Inline, 1)

	e := &Email{}
	e.AddImages(a, b)
	assert.Len(t, e.Images, 1)
}

func TestSubjPercent(t *testing.T) {
	assert.Equal(t, "скидка 50%", New().Subj("скидка 50%").Done().Subj)
	assert.Equal(t, "скидка 50%", New().Subj("скидка %d%%", 50).Done().Subj)
}

func encodeTo(t *testing.T, e encoding.Encoding, s string) string {
	t.Helper()
	b, err := e.NewEncoder().String(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestPackJSONKeys(t *testing.T) {
	m := &Email{ID: "<1@a>", Subj: "тема", HTML: "<p>x</p>", ParserHTML: true, From: mail.Address{Address: "a@b.com"}}
	b := m.Pack()
	for _, key := range []string{`"id"`, `"subj"`, `"html"`, `"parserhtml"`, `"from"`} {
		assert.Contains(t, string(b), key)
	}
	assert.NotContains(t, string(b), `"Subj"`)

	r, err := Unpack(b)
	require.NoError(t, err)
	assert.Equal(t, m.Subj, r.Subj)
	assert.Equal(t, m.HTML, r.HTML)

	// JSON в старом формате (ключи с заглавной) тоже читается
	old, err := Unpack([]byte(`{"ID":"<2@a>","Subj":"старая","ParserHTML":true}`))
	require.NoError(t, err)
	assert.Equal(t, "<2@a>", old.ID)
	assert.Equal(t, "старая", old.Subj)
	assert.True(t, old.ParserHTML)
}

func threadMail() *Email {
	return &Email{
		From: mail.Address{Address: "a@b.com"},
		To:   mail.Address{Address: "c@d.com"},
		Subj: "re: test",
		Text: "hello",
	}
}

// renderHeaders renders m and returns the parsed header block and the whole output
func renderHeaders(t *testing.T, m *Email) (mail.Header, string) {
	res := m.Render()
	out := res.String()
	msg, err := mail.ReadMessage(strings.NewReader(out))
	require.NoError(t, err)
	return msg.Header, out
}

func TestThreadRoundTrip(t *testing.T) {
	m := threadMail()
	m.Reply = "<r3@x.com>"
	m.References = []string{"<r1@x.com>", "r2@x.com", "<r3@x.com>"}
	h, _ := renderHeaders(t, m)
	assert.Equal(t, "<r3@x.com>", h.Get("In-Reply-To"))
	assert.Equal(t, "<r1@x.com> <r2@x.com> <r3@x.com>", h.Get("References"))

	res := m.Render()
	r, err := Parse(res.Bytes())
	require.NoError(t, err)
	assert.Equal(t, "<r3@x.com>", r.Reply)
	assert.Equal(t, []string{"<r1@x.com>", "<r2@x.com>", "<r3@x.com>"}, r.References)
}

func TestThreadEmpty(t *testing.T) {
	h, out := renderHeaders(t, threadMail())
	assert.Empty(t, h["In-Reply-To"])
	assert.Empty(t, h["References"])
	assert.NotContains(t, out, "In-Reply-To")
	assert.NotContains(t, out, "References")

	m := threadMail()
	m.Reply = "  "
	m.References = []string{"", " "}
	h, _ = renderHeaders(t, m)
	assert.Empty(t, h["In-Reply-To"])
	assert.Empty(t, h["References"])
}

func TestThreadAddBrackets(t *testing.T) {
	m := threadMail()
	m.Reply = " id@host "
	h, _ := renderHeaders(t, m)
	assert.Equal(t, "<id@host>", h.Get("In-Reply-To"))
}

func TestThreadInjection(t *testing.T) {
	bad := []string{
		"<a@b>\r\nBcc: evil@x",
		"<a@b>\nBcc: evil@x",
		"<a@b>\rBcc: evil@x",
		"<a@b>\x00",
		"<a@b>\x7f",
		"<a@b>\x1b[0m",
		"<a@b> <c@d>",
		"<<a@b>>",
	}
	for _, x := range bad {
		m := threadMail()
		m.Reply = x
		m.References = []string{x, "<ok@host>"}
		h, out := renderHeaders(t, m)
		assert.Empty(t, h["Bcc"], "%q", x)
		assert.Empty(t, h["In-Reply-To"], "%q", x)
		assert.NotContains(t, out, "evil@x", "%q", x)
		assert.NotContains(t, out, "Bcc", "%q", x)
		assert.Equal(t, "<ok@host>", h.Get("References"), "%q", x)
	}
}

func TestThreadReferencesLimit(t *testing.T) {
	m := threadMail()
	for i := 0; i < 30; i++ {
		m.References = append(m.References, fmt.Sprintf("<m%d@host>", i))
	}
	h, _ := renderHeaders(t, m)
	ids := strings.Fields(h.Get("References"))
	require.Len(t, ids, 20)
	assert.Equal(t, "<m10@host>", ids[0])
	assert.Equal(t, "<m29@host>", ids[19])
}

func TestParseThreadFolded(t *testing.T) {
	raw := "From: a@b.com\r\nTo: c@d.com\r\nSubject: re\r\n" +
		"In-Reply-To: <r3@x.com> (comment)\r\n" +
		"References: <r1@x.com>\r\n  <r2@x.com>,\r\n\t<r3@x.com>   r4@x.com\r\n" +
		"Content-Type: text/plain\r\n\r\nbody\r\n"
	r, err := Parse([]byte(raw))
	require.NoError(t, err)
	assert.Equal(t, "<r3@x.com>", r.Reply)
	assert.Equal(t, []string{"<r1@x.com>", "<r2@x.com>", "<r3@x.com>"}, r.References)
}

func TestParseThreadTolerant(t *testing.T) {
	raw := "From: a@b.com\r\nTo: c@d.com\r\nSubject: re\r\n" +
		"In-Reply-To: r1@x.com\r\nReferences: r1@x.com, r2@x.com\r\n" +
		"Content-Type: text/plain\r\n\r\nbody\r\n"
	r, err := Parse([]byte(raw))
	require.NoError(t, err)
	assert.Equal(t, "<r1@x.com>", r.Reply)
	assert.Equal(t, []string{"<r1@x.com>", "<r2@x.com>"}, r.References)

	raw = "From: a@b.com\r\nTo: c@d.com\r\nSubject: re\r\nIn-Reply-To:\r\nReferences: \r\n" +
		"Content-Type: text/plain\r\n\r\nbody\r\n"
	r, err = Parse([]byte(raw))
	require.NoError(t, err)
	assert.Empty(t, r.Reply)
	assert.Empty(t, r.References)
}
