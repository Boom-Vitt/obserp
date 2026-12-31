package phiguard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type r8CapTx struct{ got *[]any }

func (c r8CapTx) Exec(_ context.Context, _ string, args ...any) (pgconn.CommandTag, error) {
	*c.got = args
	return pgconn.NewCommandTag("SELECT 1"), nil
}
func (c r8CapTx) QueryRow(_ context.Context, _ string, args ...any) pgx.Row {
	*c.got = args
	return r8Row{}
}

// R8 class 3: the knowledge-base chunk and vector writes go through the gate. A vector is numbers, not
// text, and its digits read as an ID about one payload in ten, so it goes as OpaqueText: unscreened, as
// text (a jsonb parameter under the simple protocol), while every other value is still screened.
func TestR8VectorJSONThroughGate(t *testing.T) {
	ctx := context.Background()
	r := rand.New(rand.NewSource(1))
	asText := 0
	for n := range 200 {
		v := make([]float32, 1024)
		for i := range v {
			v[i] = float32(r.NormFloat64() * 0.05)
		}
		raw, _ := json.Marshal([]map[string]any{{"id": "abcdefa1-1017-4023-8700-abcdef012345", "embedding": v}})
		if _, err := ExecPG(ctx, r8Tx{}, "select public.kb_embed_chunks($1::uuid, $2, $3::jsonb)", "org", "bge-m3", string(raw)); err != nil {
			asText++
		}
		var got []any
		if _, err := ExecPG(ctx, r8CapTx{&got}, "q", "org", "bge-m3", OpaqueText(raw)); err != nil {
			t.Fatalf("payload %d: ExecPG refused a vector: %v", n, err)
		}
		if s, ok := got[2].(string); !ok || s != string(raw) {
			t.Fatalf("payload %d: ExecPG sent %T, want the JSON as a string", n, got[2])
		}
		if err := QueryRowPG(ctx, r8CapTx{&got}, "q", "org", OpaqueText(raw)).Scan(); err != nil {
			t.Fatalf("payload %d: QueryRowPG refused a vector: %v", n, err)
		}
		if _, ok := got[1].(string); !ok {
			t.Fatalf("payload %d: QueryRowPG sent %T, want a string", n, got[1])
		}
	}
	if asText == 0 {
		t.Fatal("no vector payload read as an ID as text: the reason for OpaqueText is gone, recheck it")
	}
	// A sha256 digest the database checks against the stored text is a server value too: a real one reads as
	// an ID now and then (self-review: about 3 in 1000), and as OpaqueText it always passes.
	digestRefused := 0
	for i := range 20000 {
		sum := sha256.Sum256(fmt.Appendf(nil, "article %d", i))
		d := hex.EncodeToString(sum[:])
		if _, err := ExecPG(ctx, r8Tx{}, "q", "org", d); err != nil {
			digestRefused++
		}
		if _, err := ExecPG(ctx, r8Tx{}, "q", "org", OpaqueText(d)); err != nil {
			t.Fatalf("digest %s refused as OpaqueText: %v", d, err)
		}
	}
	if digestRefused == 0 {
		t.Fatal("no digest read as an ID as text: the reason for OpaqueText digests is gone, recheck it")
	}
	// OpaqueText never lets the other values through
	vec := OpaqueText(`[{"embedding":[0.1,0.2]}]`)
	for _, s := range []string{"HN 651187", "3109900123453", "เลขบัตร 3-1099-00123-45-3", `{"content":"HN 651187"}`} {
		if _, err := ExecPG(ctx, r8Tx{}, "q", s, vec); !errors.Is(err, ErrBlocked) {
			t.Errorf("ExecPG %q beside a vector: %v, want ErrBlocked", s, err)
		}
		if err := QueryRowPG(ctx, r8Tx{}, "q", vec, s).Scan(); !errors.Is(err, ErrBlocked) {
			t.Errorf("QueryRowPG %q beside a vector: %v, want ErrBlocked", s, err)
		}
		if err := ScreenRow(s, vec); !errors.Is(err, ErrBlocked) {
			t.Errorf("ScreenRow %q beside a vector: %v, want ErrBlocked", s, err)
		}
	}
}
