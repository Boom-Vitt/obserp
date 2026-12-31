package phiguard

// The guarded API (D3h). Every save and send in internal/datafactory and in the Data Factory and OCR
// handlers of cmd/obserpd goes through these functions, and TestGuardedWritersOnly fails on any other
// write. Each one screens the exact final bytes (the name below the store root, the file bytes, every
// SQL value and the values joined, the request URL and body, every process argument, the prompt) and
// refuses with ErrBlocked before anything reaches the disk, database, network or process. Callers
// answer ErrBlocked with the Thai patient-data notice, or count the item as dropped and show it.

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"maps"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/Boom-Vitt/obserp/internal/osjail"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	_ "golang.org/x/image/webp"
)

// screen refuses when any text, or all of them joined with a tab, holds patient data. A tab joins a
// label to its value ("HN", "651187" in two columns) but never glues two digit runs into one number.
func screen(what string, texts ...string) error {
	fields := make([]Field, 0, len(texts)+1)
	for _, t := range texts {
		fields = append(fields, Field{Name: what, Text: t})
	}
	if len(texts) > 1 {
		fields = append(fields, Field{Name: what, Text: strings.Join(texts, "\t")})
	}
	return checkWrite(fields...)
}

// checkWrite is Check with every UUID read as a break, not digits: an org, user or note ID the server
// issued is laid out 8-4-4-4-12, which no national ID is, so a clean write never aborts on one (r8).
// Caller text can be UUID-shaped too ("HN 65118700-abcd-..."), so each UUID is also read group by group,
// and either reading refusing refuses (r9).
func checkWrite(fields ...Field) error {
	groups := slices.Clone(fields)
	for i := range fields {
		fields[i].Text = reUUID.ReplaceAllString(fields[i].Text, "\n")
		groups[i].Text = reUUID.ReplaceAllStringFunc(groups[i].Text, func(u string) string { return strings.ReplaceAll(u, "-", "\n") })
	}
	err := Check(fields...)
	if err == nil && !slices.Equal(fields, groups) {
		err = Check(groups...)
	}
	return err
}

// CheckName screens names as a store would, before any part of them is dropped: an upload's name as sent (r10).
func CheckName(names ...string) error { return screenName(names...) }

// screenName reads a name below a store root one folder per line and whole, so digits in two folders
// never join into an ID while "An/651187" still reads as one. The root itself comes from config.
func screenName(names ...string) error {
	var fields []Field
	for _, n := range names {
		p := filepath.ToSlash(n)
		fields = append(fields, Field{Name: "name", Text: strings.ReplaceAll(p, "/", "\n")}, Field{Name: "name", Text: p})
	}
	return checkWrite(fields...)
}

// WriteFile screens name and data, then writes dir/name atomically. dir is a store root from config.
func WriteFile(dir, name string, data []byte, perm os.FileMode) error {
	if err := screenName(name); err != nil {
		return err
	}
	if err := checkWrite(Field{Name: "file", Text: string(data)}); err != nil {
		return err
	}
	return writeAtomic(filepath.Join(dir, name), data, perm)
}

// WriteDerived writes a file that is not text (an image, a PDF, model weights). Its name and text, the
// readable content the caller extracted from it, are screened; the bytes themselves are not.
func WriteDerived(dir, name string, data []byte, perm os.FileMode, text string) error {
	if err := screenName(name); err != nil {
		return err
	}
	if err := checkWrite(Field{Name: "file text", Text: text}); err != nil {
		return err
	}
	return writeAtomic(filepath.Join(dir, name), data, perm)
}

// AppendFile screens name and data, then appends data to dir/name, creating it with perm.
func AppendFile(dir, name string, data []byte, perm os.FileMode) error {
	if err := screenName(name); err != nil {
		return err
	}
	if err := checkWrite(Field{Name: "file", Text: string(data)}); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_APPEND|os.O_CREATE|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// OpenFile screens name and opens dir/name. The scan still refuses any Write on the returned file in
// the guarded packages, so it serves locks and reads, never a way around WriteFile.
func OpenFile(dir, name string, flag int, perm os.FileMode) (*os.File, error) {
	if err := screenName(name); err != nil {
		return nil, err
	}
	return os.OpenFile(filepath.Join(dir, name), flag, perm)
}

// MkdirAll screens name and creates dir/name with its parents.
func MkdirAll(dir, name string, perm os.FileMode) error {
	if err := screenName(name); err != nil {
		return err
	}
	return os.MkdirAll(filepath.Join(dir, name), perm)
}

// SymlinkInNewDir screens the target and both names before creating an exclusive private directory.
func SymlinkInNewDir(root, name, target, alias string) error {
	if err := screenName(name, target, alias); err != nil {
		return err
	}
	if !filepath.IsLocal(name) || !filepath.IsLocal(alias) {
		return os.ErrInvalid
	}
	dir := filepath.Join(root, name)
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	return os.Symlink(target, filepath.Join(dir, alias))
}

// MkdirTemp screens pattern and creates a new folder in dir.
func MkdirTemp(dir, pattern string) (string, error) {
	if err := screenName(pattern); err != nil {
		return "", err
	}
	return os.MkdirTemp(dir, pattern)
}

// Rename screens both names and renames dir/oldName to dir/newName.
func Rename(dir, oldName, newName string) error {
	if err := screenName(oldName, newName); err != nil {
		return err
	}
	return os.Rename(filepath.Join(dir, oldName), filepath.Join(dir, newName))
}

// Link screens both names and hard-links dir/oldName as dir/newName.
func Link(dir, oldName, newName string) error {
	if err := screenName(oldName, newName); err != nil {
		return err
	}
	return os.Link(filepath.Join(dir, oldName), filepath.Join(dir, newName))
}

func writeAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".df-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// Execer, Querier and Preparer are satisfied by *sql.DB, *sql.Tx and *sql.Conn.
type Execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

type Querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

type Preparer interface {
	PrepareContext(ctx context.Context, query string) (*sql.Stmt, error)
}

// Opaque marks a value that is not text, such as an embedding vector: it is stored as is, unscreened.
type Opaque []byte

// OpaqueText is Opaque for a server value sent as text, such as a vector's JSON or a digest the database
// checks: their digits can read as an ID. Text, because a jsonb parameter takes text under the simple
// protocol too (bytes would be bytea).
type OpaqueText string

// sqlArgs screens the query and every value one by one and joined, and unwraps Opaque values.
func sqlArgs(query string, args []any) ([]any, error) {
	vals := make([]any, len(args))
	var texts []string
	for i, a := range args {
		vals[i] = a
		if n, ok := a.(sql.NamedArg); ok {
			a = n.Value
		}
		switch v := a.(type) {
		case Opaque:
			vals[i] = []byte(v)
			continue
		case OpaqueText:
			vals[i] = string(v)
			continue
		case nil:
			continue
		case string:
			texts = append(texts, v)
		case []byte:
			texts = append(texts, string(v))
		case json.RawMessage:
			texts = append(texts, JSONReadings(string(v))...)
		case *string:
			if v != nil {
				texts = append(texts, *v)
			}
		case sql.NullString:
			texts = append(texts, v.String)
		default:
			texts = append(texts, fmt.Sprint(v))
		}
	}
	if err := Check(Field{Name: "sql", Text: query}); err != nil {
		return nil, err
	}
	if err := screen("row", texts...); err != nil {
		return nil, err
	}
	return vals, nil
}

// Exec screens the query and its values, then runs it.
func Exec(ctx context.Context, db Execer, query string, args ...any) (sql.Result, error) {
	vals, err := sqlArgs(query, args)
	if err != nil {
		return nil, err
	}
	return db.ExecContext(ctx, query, vals...)
}

// Query screens the query and its values, then runs it: a write that returns rows (RETURNING) or a
// query whose text is built at run time.
func Query(ctx context.Context, db Querier, query string, args ...any) (*sql.Rows, error) {
	vals, err := sqlArgs(query, args)
	if err != nil {
		return nil, err
	}
	return db.QueryContext(ctx, query, vals...)
}

// QueryRow is Query for one row: Scan returns the refusal, a query error or sql.ErrNoRows.
func QueryRow(ctx context.Context, db Querier, query string, args ...any) Row {
	rows, err := Query(ctx, db, query, args...)
	return Row{rows, err}
}

// Row is the result of QueryRow.
type Row struct {
	rows *sql.Rows
	err  error
}

func (r Row) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	defer func() { _ = r.rows.Close() }()
	if !r.rows.Next() {
		if err := r.rows.Err(); err != nil {
			return err
		}
		return sql.ErrNoRows
	}
	if err := r.rows.Scan(dest...); err != nil {
		return err
	}
	return r.rows.Close()
}

// GatedExec is Exec on a Gated context (data factory, OCR, knowledge); an ungated one (ERP chat memory)
// keeps its own gate, as in ModelRequest.
func GatedExec(ctx context.Context, db Execer, query string, args ...any) (sql.Result, error) {
	if Gated(ctx) {
		return Exec(ctx, db, query, args...)
	}
	return db.ExecContext(ctx, query, args...)
}

// PGTx is the part of a pgx transaction that writes.
type PGTx interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// ExecPG is Exec on a pgx transaction.
func ExecPG(ctx context.Context, tx PGTx, query string, args ...any) (pgconn.CommandTag, error) {
	vals, err := sqlArgs(query, args)
	if err != nil {
		return pgconn.CommandTag{}, err
	}
	return tx.Exec(ctx, query, vals...)
}

type errRow struct{ err error }

func (r errRow) Scan(...any) error { return r.err }

// QueryRowPG is Query on a pgx transaction, for a write that returns one row: a refused row's Scan
// returns the refusal.
func QueryRowPG(ctx context.Context, tx PGTx, query string, args ...any) pgx.Row {
	vals, err := sqlArgs(query, args)
	if err != nil {
		return errRow{err}
	}
	return tx.QueryRow(ctx, query, vals...)
}

// ScreenRow screens row values exactly as Exec and Stmt.Exec do, so a writer can leave out and count an
// item before a batch, instead of failing the batch on it.
func ScreenRow(args ...any) error {
	_, err := sqlArgs("", args)
	return err
}

// Stmt is a prepared statement whose every Exec is screened.
type Stmt struct{ stmt *sql.Stmt }

// Prepare screens the query and prepares it.
func Prepare(ctx context.Context, db Preparer, query string) (*Stmt, error) {
	if err := Check(Field{Name: "sql", Text: query}); err != nil {
		return nil, err
	}
	st, err := db.PrepareContext(ctx, query)
	if err != nil {
		return nil, err
	}
	return &Stmt{stmt: st}, nil
}

// Exec screens the values, then runs the statement.
func (s *Stmt) Exec(ctx context.Context, args ...any) (sql.Result, error) {
	vals, err := sqlArgs("", args)
	if err != nil {
		return nil, err
	}
	return s.stmt.ExecContext(ctx, vals...)
}

// Close closes the statement.
func (s *Stmt) Close() error { return s.stmt.Close() }

// rePayload is a base64 run: a data: URL, or a bare run of 256 or more base64 characters (a bare "images"
// field). One that decodes, whole, to an image is not text: read as letters, a megabyte of image spells
// "/hn123" about one time in twelve. Any other run is caller text (r8).
var rePayload = regexp.MustCompile(`data:[\w.+-]+/[\w.+-]+;base64,[A-Za-z0-9+/=]*|[A-Za-z0-9+/]{256,}={0,2}`)

// reJSONString is one JSON string literal.
var reJSONString = regexp.MustCompile(`"(?:[^"\\]|\\.)*"`)

// JSONReadings are the readings of JSON the server wrote (an application/json reply, a json.RawMessage column):
// as written and, when it is valid JSON, with each string's escapes decoded and its quotes kept, so "\u0048N"
// reads as HN (item 271, d2b A2). The caller screens each and holds if either holds (review 1): the decoded
// reading only adds, so an escaped break never lends a number a tax label the written text lacks, and invalid
// UTF-8, which decoding turns into U+FFFD, still holds as written. A decoded NUL reads as a break.
func JSONReadings(s string) []string {
	if !json.Valid([]byte(s)) {
		return []string{s}
	}
	d := reJSONString.ReplaceAllStringFunc(s, func(lit string) string {
		var v string
		if json.Unmarshal([]byte(lit), &v) != nil {
			return lit
		}
		return `"` + strings.ReplaceAll(v, "\x00", "\n") + `"`
	})
	out := []string{s}
	if d != s {
		out = append(out, d)
	}
	// One leaf a line after its nearest key, so a key ({"AN":"651187"}) or a quote ("6612345/67") never stands
	// between a label and its number or a number and its boundary (item 271 review 2).
	var v any
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	if dec.Decode(&v) == nil {
		var b strings.Builder
		var walk func(key string, v any)
		walk = func(key string, v any) {
			switch v := v.(type) {
			case map[string]any:
				for _, k := range slices.Sorted(maps.Keys(v)) {
					walk(k, v[k])
				}
			case []any:
				for _, e := range v {
					walk(key, e)
				}
			default:
				fmt.Fprintf(&b, "%s: %v\n", key, v)
			}
		}
		walk("", v)
		out = append(out, strings.ReplaceAll(b.String(), "\x00", "\n"))
	}
	return out
}

// withoutImages leaves out each base64 run that is one whole image and reads every other run twice: as its
// letters and as what it decodes to.
func withoutImages(s string) string {
	return rePayload.ReplaceAllStringFunc(s, func(m string) string {
		b, err := base64.StdEncoding.DecodeString(m[strings.Index(m, ",")+1:])
		if err == nil && wholeImage(b) {
			return ""
		}
		return m + "\n" + strings.ToValidUTF8(strings.ReplaceAll(string(b), "\x00", "\n"), "\n")
	})
}

// wholeImage reports whether b is one image file with nothing after its end, so no caller text rides behind it.
// shortcut: bytes inside a crafted image (a private chunk) are not read, nor a JPEG or GIF end marker repeated
// after trailing text; walk segments, or decode and re-encode, if a sender ever builds images from caller text.
func wholeImage(b []byte) bool {
	if _, _, err := image.DecodeConfig(bytes.NewReader(b)); err != nil {
		return false
	}
	switch {
	case bytes.HasPrefix(b, []byte("\x89PNG")): // r9: the first end chunk is the end, so text cannot sit before a second
		return bytes.Index(b, []byte("IEND\xaeB`\x82")) == len(b)-8
	case bytes.HasPrefix(b, []byte("\xff\xd8")):
		return bytes.HasSuffix(b, []byte("\xff\xd9"))
	case bytes.HasPrefix(b, []byte("GIF8")):
		return bytes.HasSuffix(b, []byte(";"))
	case bytes.HasPrefix(b, []byte("RIFF")):
		return len(b) == 8+int(binary.LittleEndian.Uint32(b[4:8]))
	}
	return false
}

// GuardedDial screens the destination before DNS. A caller must also supply
// a Control hook to authorize every resolved address at connect time.
func GuardedDial(d net.Dialer) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		if d.Control == nil || d.ControlContext != nil || (network != "tcp" && network != "tcp4" && network != "tcp6") {
			return nil, ErrBlocked
		}
		host, _, err := net.SplitHostPort(address)
		if err != nil || host == "" || strings.ContainsAny(host, "@/\\?#") || Redact(host) != host {
			return nil, ErrBlocked
		}
		if err := screen("destination", host); err != nil {
			return nil, err
		}
		return d.DialContext(ctx, network, address)
	}
}

// NewRequest screens the URL and the body, with base64 payloads left out, then builds the request.
func NewRequest(ctx context.Context, method, url string, body []byte) (*http.Request, error) {
	if err := Check(Field{Name: "url", Text: url}, Field{Name: "body", Text: withoutImages(string(body))}); err != nil {
		return nil, err
	}
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	return http.NewRequestWithContext(ctx, method, url, r)
}

// Command screens every argument, one by one and joined, then builds the process. A path below root
// (the store root, from config) is read like a WriteFile name: below root, per folder and whole. Any
// other absolute path comes from config or the model catalog and is read per folder.
func Command(ctx context.Context, root, name string, args ...string) (*exec.Cmd, error) {
	if err := screenArgs(root, args); err != nil {
		return nil, err
	}
	return exec.CommandContext(ctx, name, args...), nil
}

// JailCommand is Command for a process in an osjail sandbox. The policy's paths come from config and
// from these arguments.
func JailCommand(ctx context.Context, p osjail.Policy, root, name string, args ...string) (*exec.Cmd, error) {
	if err := screenArgs(root, args); err != nil {
		return nil, err
	}
	return osjail.Command(ctx, p, name, args...)
}

func screenArgs(root string, args []string) error {
	var texts []string
	for _, a := range args {
		rel, err := filepath.Rel(root, a)
		switch {
		case root != "" && filepath.IsAbs(a) && err == nil && !strings.HasPrefix(rel, ".."):
			texts = append(texts, strings.ReplaceAll(filepath.ToSlash(rel), "/", "\n"), filepath.ToSlash(rel))
		case filepath.IsAbs(a):
			texts = append(texts, strings.ReplaceAll(filepath.ToSlash(a), "/", "\n"))
		default:
			texts = append(texts, a)
		}
	}
	return screen("argument", texts...)
}

// Call screens the exact texts a model, tool or store outside these packages receives, then calls
// send. TestGuardedWritersOnly allows a send through a func value or an outside store only inside it.
func Call[T any](texts []string, send func() (T, error)) (T, error) {
	if err := screen("sent", texts...); err != nil {
		var zero T
		return zero, err
	}
	return send()
}

// Do is Call for a send that returns only an error.
func Do(texts []string, send func() error) error {
	if err := screen("sent", texts...); err != nil {
		return err
	}
	return send()
}

type gateKey struct{}

// Gate marks ctx as a data factory, OCR or knowledge path: a shared model send on it screens its final request.
func Gate(ctx context.Context) context.Context { return context.WithValue(ctx, gateKey{}, true) }

// Gated reports whether ctx was marked by Gate.
func Gated(ctx context.Context) bool { v, _ := ctx.Value(gateKey{}).(bool); return v }

// NoticeTH answers a response or a send refused because it holds patient data.
const NoticeTH = "ผลลัพธ์นี้มีข้อมูลระบุตัวผู้ป่วย จึงไม่ได้แสดงหรือส่งออก"

// ModelRequest builds a request to a local model. On a Gated context (data factory, OCR, knowledge) it screens
// the whole final body and URL first, like NewRequest; an ungated one (ERP chat) keeps its own gate.
func ModelRequest(ctx context.Context, method, url string, body []byte) (*http.Request, error) {
	if Gated(ctx) {
		return NewRequest(ctx, method, url, body)
	}
	return http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
}

// Send screens the exact bytes for a process stdin or another stream, then writes them; refused, it writes nothing.
func Send(w io.Writer, data []byte) error {
	if err := screen("sent", withoutImages(string(data))); err != nil {
		return err
	}
	_, err := w.Write(data)
	return err
}

type sendWriter struct{ w io.Writer }

func (s sendWriter) Write(p []byte) (int, error) {
	if err := Send(s.w, p); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Writer makes every Write to w a Send. Write one whole message per call, as json.Encoder does.
func Writer(w io.Writer) io.Writer { return sendWriter{w} }

// Pipe is cmd.StdinPipe whose every Write is a Send.
func Pipe(cmd *exec.Cmd) (io.WriteCloser, error) {
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	return struct {
		io.Writer
		io.Closer
	}{sendWriter{in}, in}, nil
}

// Respond makes a handler's response a guarded send (D3i): the body is held in memory and screened whole,
// with its file name, before it leaves; a refusal answers 422 with NoticeTH. Only image, audio, video and
// font bodies pass straight through (images are screened when OCR reads them). The request context is Gated.
// shortcut: a download is held in memory whole, fine for exports of a few MB; stream with a rolling screen if they grow.
func Respond(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s := &screenedResponse{ResponseWriter: w, labels: &taxLabels{}}
		q, _ := url.QueryUnescape(r.URL.RawQuery)
		_, _ = fmt.Fprintf(&s.asked, "%s\n%s\n%s\n", r.URL.Path, r.URL.RawQuery, q)
		if r.Body != nil {
			r.Body = struct {
				io.Reader
				io.Closer
			}{io.TeeReader(r.Body, &s.asked), r.Body}
		}
		h(s, r.WithContext(context.WithValue(Gate(r.Context()), taxLabelsKey{}, s.labels)))
		s.finish()
	}
}

type screenedResponse struct {
	http.ResponseWriter
	status        int
	pass, refused bool
	body          bytes.Buffer
	labels        *taxLabels
	asked         callerHex
}

// callerHex keeps every hex run of 16 or more (a graph node digest and longer) the caller sent in this request,
// URL and body, in lower case.
type callerHex struct {
	mu   sync.Mutex
	run  []byte
	runs []string
}

func (c *callerHex) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, b := range p {
		if 'A' <= b && b <= 'F' {
			b += 'a' - 'A'
		}
		if '0' <= b && b <= '9' || 'a' <= b && b <= 'f' {
			c.run = append(c.run, b)
			continue
		}
		c.end()
	}
	return len(p), nil
}

func (c *callerHex) end() {
	if len(c.run) >= 16 {
		c.runs = append(c.runs, string(c.run))
	}
	c.run = c.run[:0]
}

// sent reports whether the caller sent hex run m in this request.
func (c *callerHex) sent(m string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.end()
	return slices.ContainsFunc(c.runs, func(r string) bool { return strings.Contains(r, m) })
}

type taxLabelsKey struct{}

type taxLabels struct {
	mu  sync.Mutex
	ids []string
}

// LabelTaxID tells the screen of this request's response (see Respond) that the handler proved id is printed
// under its tax label in this request's own source text: exactly one "taxId":"<id>" of the final bytes then reads
// as labelled. The same number anywhere else, or a second copy, is screened as before (D3i).
func LabelTaxID(ctx context.Context, id string) {
	if l, _ := ctx.Value(taxLabelsKey{}).(*taxLabels); l != nil && id != "" {
		l.mu.Lock()
		l.ids = append(l.ids, id)
		l.mu.Unlock()
	}
}

// WithTaxIDLabels is s as the screen reads it: one "taxId":"<id>" per proven id carries the tax label the
// gate already exempts. Use it only on the text a screen reads, never on the bytes stored or sent.
func WithTaxIDLabels(s string, ids ...string) string {
	for _, id := range ids {
		if id == "" {
			continue
		}
		s = strings.Replace(s, `"taxId":"`+id+`"`, `"taxId":"เลขประจำตัวผู้เสียภาษี `+id+`"`, 1)
	}
	return s
}

// reServerID matches hex digests, doc IDs, UUIDs and graph node IDs the server makes; a digit run inside one is
// not an ID. A dashless all-digit run is kept and read, and so is a hex run the caller sent (r8); no national ID
// is laid out 8-4-4-4-12 like a UUID. A graph node ID is a kind and 16 hex of a path's sha256, the shape
// datafactory's reDigestNodeID passes to its store as OpaqueText: its path decides whether it looks like an ID.
const uuidPattern = `[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`

var (
	reUUID     = regexp.MustCompile(`\b` + uuidPattern + `\b`)
	reServerID = regexp.MustCompile(`\b(?:` + uuidPattern + `|[0-9a-f]{24,}|(?:file|dataset|folder|community(?::cat)?|entity:[a-z]+):[0-9a-f]{16})\b`)
)

// serverRoots holds directories the server chose itself, such as its data store; they are config, not caller data.
var serverRoots sync.Map

// ServerRoot names a directory the server itself chose. The final-bytes screen does not read that exact path
// as caller data, so its digits are no ID; the same digits anywhere else are still screened (D3i).
func ServerRoot(dir string) {
	if dir = filepath.Clean(dir); len(dir) > 1 {
		serverRoots.Store(dir, struct{}{})
	}
}

func withoutServerIDs(s string, sent func(string) bool) string {
	serverRoots.Range(func(k, _ any) bool { s = strings.ReplaceAll(s, k.(string), ""); return true })
	return reServerID.ReplaceAllStringFunc(s, func(m string) string {
		if hex := m[strings.LastIndexByte(m, ':')+1:]; strings.Trim(hex, "0123456789") == "" || sent(hex) {
			return m
		}
		return ""
	})
}

func (s *screenedResponse) WriteHeader(code int) {
	if s.status != 0 {
		return
	}
	s.status = code
	ct := s.Header().Get("Content-Type")
	if !slices.ContainsFunc([]string{"image/", "audio/", "video/", "font/"}, func(p string) bool { return strings.HasPrefix(ct, p) }) {
		return
	}
	if screen("sent", s.Header().Get("Content-Disposition")) != nil {
		s.refused = true
		refuse(s.ResponseWriter)
		return
	}
	s.pass = true
	s.ResponseWriter.WriteHeader(code)
}

func (s *screenedResponse) Write(p []byte) (int, error) {
	if s.status == 0 {
		s.WriteHeader(http.StatusOK)
	}
	if s.refused {
		return 0, ErrBlocked
	}
	if s.pass {
		return s.ResponseWriter.Write(p)
	}
	return s.body.Write(p)
}

func (s *screenedResponse) finish() {
	if s.status == 0 || s.pass || s.refused {
		return
	}
	s.labels.mu.Lock()
	body := s.body.String()
	// A2: a reply the server declares as JSON is read as written and decoded; any other body as written (strict).
	bodies := []string{body}
	if mt, _, _ := mime.ParseMediaType(s.Header().Get("Content-Type")); mt == "application/json" || strings.HasSuffix(mt, "+json") {
		bodies = JSONReadings(body)
	}
	var reads []string
	for _, b := range bodies {
		reads = append(reads, WithTaxIDLabels(withoutServerIDs(withoutImages(b), s.asked.sent), s.labels.ids...))
	}
	s.labels.mu.Unlock()
	if screen("sent", append(reads, s.Header().Get("Content-Disposition"))...) != nil {
		refuse(s.ResponseWriter)
		return
	}
	s.ResponseWriter.WriteHeader(s.status)
	_, _ = s.ResponseWriter.Write(s.body.Bytes())
}

func refuse(w http.ResponseWriter) {
	h := w.Header()
	h.Del("Content-Length")
	h.Del("Content-Disposition")
	h.Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusUnprocessableEntity)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": "patient_data_blocked", "message": NoticeTH})
}

// ErrUploadTooLarge: the whole upload passed its cap, and none of it was kept.
var ErrUploadTooLarge = errors.New("upload too large")

// ErrUploadConflict: one form field came twice with different non-blank values.
var ErrUploadConflict = errors.New("upload form field repeated with a different value")

// ErrUploadField: a form part has no readable name (a malformed, missing, repeated or non-form-data disposition) or a value
// past its cap. It is a bad request, never a value read as absent (r10).
var ErrUploadField = errors.New("upload form part unreadable")

// Part is one uploaded file held in memory, Name as sent (folders kept). Over is set, and Data nil, when it passed
// the per-file cap.
type Part struct {
	Field, Name string
	Data        []byte
	Over        bool
}

// ReadUpload reads a multipart body as a stream into memory, so no unscreened byte reaches a temp file
// (ParseMultipartForm spills past 32 MiB). A file over maxFile is drained and marked Over; a body over
// maxTotal is ErrUploadTooLarge; a part with no readable name, or a form value over maxFile, is ErrUploadField. Values of the query, then of the form, come
// back by name, the first non-blank one kept; a malformed query is an error (r9: never read as absent).
func ReadUpload(w http.ResponseWriter, r *http.Request, maxFile, maxTotal int64) ([]Part, map[string]string, error) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return nil, nil, err
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxTotal)
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, nil, err
	}
	var parts []Part
	values := map[string]string{}
	// r8: a blank or repeated value never overrides an earlier one; a different one refuses.
	keep := func(k, v string) error {
		switch old := values[k]; {
		case strings.TrimSpace(old) == "":
			values[k] = v
		case strings.TrimSpace(v) != "" && v != old:
			return ErrUploadConflict
		}
		return nil
	}
	for k, vs := range query {
		for _, v := range vs {
			if err := keep(k, v); err != nil {
				return nil, nil, err
			}
		}
	}
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			return parts, values, nil
		}
		if err != nil {
			return nil, nil, uploadErr(err)
		}
		data, err := io.ReadAll(io.LimitReader(p, maxFile+1))
		if err != nil {
			return nil, nil, uploadErr(err)
		}
		// FormName is "" for a malformed or non-form-data disposition, and FileName drops the folders (r10).
		// Both read the first of repeated dispositions where another reader takes the last, so a part that
		// names its field twice is refused too (r11: role after folder stored org-wide).
		_, disp, err := mime.ParseMediaType(p.Header.Get("Content-Disposition"))
		if err != nil || p.FormName() == "" || len(p.Header.Values("Content-Disposition")) != 1 {
			return nil, nil, ErrUploadField
		}
		if disp["filename"] == "" {
			if int64(len(data)) > maxFile { // r9: a cut value could read blank
				return nil, nil, ErrUploadField
			}
			if err := keep(p.FormName(), string(data)); err != nil {
				return nil, nil, err
			}
			continue
		}
		part := Part{Field: p.FormName(), Name: disp["filename"], Data: data}
		if int64(len(data)) > maxFile {
			if _, err := io.Copy(io.Discard, p); err != nil {
				return nil, nil, uploadErr(err)
			}
			part.Data, part.Over = nil, true
		}
		parts = append(parts, part)
	}
}

func uploadErr(err error) error {
	if mb := new(http.MaxBytesError); errors.As(err, &mb) {
		return ErrUploadTooLarge
	}
	return err
}
