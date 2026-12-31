package bundle

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Security events (docs/SECURITY_EVENTS.md). The sign-in gateway is the only
// place that sees a refused password or a lockout, so it reports them to the
// database. The typed identifier is passed to find the account and is not
// stored; the password is never read here.

// recordLoginEvent is a variable so tests can observe the gateway without a database.
var recordLoginEvent = func(event, identity, scope, ip, userAgent string) {
	sql := "select public.record_login_event(" + sqlText(event) + "," + sqlText(identity) + "," +
		sqlText(scope) + "," + sqlText(ip) + "," + sqlText(truncate(userAgent, 300)) + ")"
	if err := securityQuery(sql); err != nil {
		securityFallback(map[string]any{"source": "auth", "event": event, "scope": scope})
	}
}

// The native gateway resolves the factor owner in the database; codes and credentials never enter the event.
var recordMFAEvent = func(factor, event, scope, ip, userAgent string) {
	sql := "select public.record_mfa_attempt(" + sqlText(factor) + "::uuid," + sqlText(event) + "," +
		sqlText(scope) + "," + sqlText(ip) + "," + sqlText(truncate(userAgent, 300)) + ")"
	if err := securityQuery(sql); err != nil {
		securityFallback(map[string]any{"source": "mfa", "event": event, "scope": scope})
	}
}

// securityQuery tries twice with a short deadline: a slow database must not
// hold a sign-in response for long.
func securityQuery(sql string) error {
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_, err = queryPostgres(ctx, pgAddr(), "boombignose", "boombignose", sql)
		cancel()
		if err == nil {
			return nil
		}
	}
	return err
}

// sqlText encodes untrusted text as hex, so no input can end the literal.
func sqlText(value string) string {
	return "convert_from(decode('" + hex.EncodeToString([]byte(strings.ToValidUTF8(value, ""))) + "','hex'),'utf8')"
}

func truncate(value string, limit int) string {
	if len(value) > limit {
		return value[:limit]
	}
	return value
}

// securityFallback keeps an event the database refused in a private file next
// to the data directory (the ERP server uses the same file). It holds no
// identifier, address or credential. A failure here is printed, never dropped
// without a trace.
func securityFallback(event map[string]any) {
	running.Lock()
	data := running.data
	running.Unlock()
	event["at"] = time.Now().UTC().Format(time.RFC3339)
	line, err := json.Marshal(event)
	if err == nil && data == "" {
		err = errors.New("no data directory")
	}
	if err == nil {
		var file *os.File
		file, err = os.OpenFile(filepath.Join(filepath.Dir(data), "security-events.fallback.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err == nil {
			_, err = file.Write(append(line, '\n'))
			if closeErr := file.Close(); err == nil {
				err = closeErr
			}
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "security event was not recorded and the local fallback failed:", event["source"], event["event"])
		return
	}
	fmt.Fprintln(os.Stderr, "security event was kept in the local fallback file:", event["source"], event["event"])
}

var operatorUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// operatorAllowlistSQL reports the applied allowlist; the database records one
// event per account added or removed since the last report.
func operatorAllowlistSQL(ids string) (string, error) {
	quoted := []string{}
	for _, id := range strings.Split(ids, ",") {
		if id == "" {
			continue
		}
		if !operatorUUID.MatchString(id) {
			return "", errors.New("operator allowlist is not a list of user UUIDs")
		}
		quoted = append(quoted, "'"+id+"'")
	}
	return "select public.sync_operator_allowlist(array[" + strings.Join(quoted, ",") + "]::uuid[])", nil
}

// syncOperatorAllowlist runs at every start, when the allowlist takes effect.
// It is idempotent, so a failed report is retried by the next start.
func syncOperatorAllowlist(dataDir string) {
	ids, err := nativeOperatorIDs(dataDir)
	var sql string
	if err == nil {
		sql, err = operatorAllowlistSQL(ids)
	}
	if err == nil {
		err = securityQuery(sql)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "security events: the operator allowlist was not recorded; it is reported again at the next start")
	}
}
