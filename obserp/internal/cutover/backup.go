package cutover

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/backupcrypto"
	"github.com/Boom-Vitt/obserp/internal/bundle"
	"golang.org/x/term"
)

// Backup exports or restores one loopback database, preserving owners and grants.
// export writes a custom dump and a sha256 sidecar into a directory the user chose.
// restore checks that sidecar and rejects ACL-stripped archives before pg_restore.
func Backup(ctx context.Context, args []string, stdout io.Writer, passwordFile string) error {
	runner := RealRunner
	if passwordFile != "" {
		runner = func(ctx context.Context, cmd Command) ([]byte, error) { return runTool(ctx, cmd, passwordFile) }
	}
	return backup(ctx, args, stdout, "", runner, time.Now, readBackupPassphrase)
}

func backup(ctx context.Context, args []string, stdout io.Writer, binDir string, run Runner, now func() time.Time, readPassphrase func(bool, bool) (string, error)) (result error) {
	if len(args) == 0 {
		return errors.New("backup needs export or restore")
	}
	if run == nil {
		run = RealRunner
	}
	if now == nil {
		now = time.Now
	}
	unencrypted, stdin := false, false
	filtered := []string{args[0]}
	for _, arg := range args[1:] {
		switch arg {
		case "--unencrypted":
			if unencrypted || args[0] != "export" {
				return errors.New("--unencrypted is allowed once for export only")
			}
			unencrypted = true
		case "--passphrase-stdin":
			if stdin {
				return errors.New("--passphrase-stdin was repeated")
			}
			stdin = true
		default:
			filtered = append(filtered, arg)
		}
	}
	args = filtered
	switch args[0] {
	case "export":
		url, dir, err := backupFlags(args[1:], "--url", "--dir")
		if err != nil {
			return err
		}
		if _, err := ParseLocalURL(url); err != nil {
			return err
		}
		passphrase := ""
		if unencrypted {
			if stdin {
				return errors.New("--passphrase-stdin cannot be combined with --unencrypted")
			}
		} else {
			if readPassphrase == nil {
				return errors.New("encrypted export requires a passphrase")
			}
			passphrase, err = readPassphrase(stdin, true)
			if err != nil {
				return err
			}
			if err = backupcrypto.ValidatePassphrase(passphrase); err != nil {
				return err
			}
		}
		return exportBackup(ctx, url, dir, stdout, binDir, run, now, passphrase)
	case "restore":
		url, file, err := backupFlags(args[1:], "--url", "--file")
		if err != nil {
			return err
		}
		if err := verifyChecksum(file); err != nil {
			return err
		}
		if strings.HasSuffix(file, ".dump.age") {
			if readPassphrase == nil {
				return errors.New("encrypted restore requires a passphrase")
			}
			passphrase, err := readPassphrase(stdin, false)
			if err != nil {
				return err
			}
			staged, cleanup, err := decryptedBackup(file, passphrase)
			if err != nil {
				return err
			}
			defer func() { result = errors.Join(result, cleanup()) }()
			return restoreVerifiedBackup(ctx, url, staged, stdout, binDir, run)
		}
		if stdin {
			return errors.New("--passphrase-stdin requires an encrypted backup")
		}
		return restoreVerifiedBackup(ctx, url, file, stdout, binDir, run)
	default:
		return errors.New("backup needs export or restore")
	}
}

func backupFlags(args []string, urlFlag, otherFlag string) (string, string, error) {
	var url, other string
	for i := 0; i < len(args); i++ {
		flag := args[i]
		value := ""
		if flag != urlFlag && flag != otherFlag {
			if strings.HasPrefix(flag, urlFlag+"=") || strings.HasPrefix(flag, otherFlag+"=") {
				flag, value, _ = strings.Cut(flag, "=")
			} else {
				return "", "", errors.New("unknown backup flag")
			}
		}
		if value == "" {
			if i+1 >= len(args) {
				return "", "", fmt.Errorf("%s needs a value", flag)
			}
			i++
			value = args[i]
		}
		switch flag {
		case urlFlag:
			if url != "" {
				return "", "", errors.New("unknown backup flag")
			}
			url = value
		case otherFlag:
			if other != "" {
				return "", "", errors.New("unknown backup flag")
			}
			other = value
		default:
			return "", "", errors.New("unknown backup flag")
		}
	}
	if url == "" || other == "" {
		return "", "", errors.New("backup needs a local database and a folder or file")
	}
	return url, other, nil
}

func exportBackup(ctx context.Context, rawURL, dir string, stdout io.Writer, binDir string, run Runner, now func() time.Time, passphrase string) (result error) {
	ep, err := ParseLocalURL(rawURL)
	if err != nil {
		return err
	}
	if err := safeBackupDir(dir); err != nil {
		return err
	}
	name := "boombignose-" + now().UTC().Format("20060102T150405Z") + ".dump"
	if passphrase != "" {
		name += ".age"
	}
	file := filepath.Join(dir, name)
	if err := safeBackupPath(file); err != nil {
		return err
	}
	if _, err := os.Stat(file); err == nil {
		return errors.New("backup path already exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return errors.New("backup path is not a new file")
	}
	staging, err := bundle.BackupStagingDir()
	if err != nil {
		return errors.New("could not create private backup staging")
	}
	defer func() { result = errors.Join(result, removeBackupStaging(staging)) }()
	dumpPath := filepath.Join(staging, "backup.dump")
	dumpBin, err := findTool(binDir, "pg_dump")
	if err != nil {
		return err
	}
	cmd, err := backupDumpArgs(dumpBin, ep, dumpPath)
	if err != nil {
		return err
	}
	if _, err := run(ctx, cmd); err != nil {
		return err
	}
	if err := dumpHeaderOK(dumpPath); err != nil {
		return err
	}
	source, err := os.Open(dumpPath)
	if err != nil {
		return errors.New("backup staging could not be read")
	}
	defer source.Close()
	output, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return errors.New("backup path is not a new file")
	}
	if passphrase != "" {
		err = backupcrypto.Encrypt(output, source, passphrase)
	} else {
		_, err = io.Copy(output, source)
	}
	closeErr := output.Close()
	if err != nil || closeErr != nil {
		_ = os.Remove(file)
		return errors.New("backup export failed")
	}
	if err := writeChecksum(file); err != nil {
		_ = os.Remove(file)
		return err
	}
	if passphrase == "" {
		if _, err := fmt.Fprintln(stdout, "WARNING: unencrypted backup exposes sensitive data from every workspace."); err != nil {
			return err
		}
	}
	if _, err := fmt.Fprintf(stdout, "wrote %s\nchecksum %s\n", file, file+".sha256"); err != nil {
		return err
	}
	return nil
}

func restoreVerifiedBackup(ctx context.Context, rawURL, file string, stdout io.Writer, binDir string, run Runner) (result error) {
	ep, err := ParseLocalURL(rawURL)
	if err != nil {
		return err
	}
	if err := dumpHeaderOK(file); err != nil {
		return err
	}
	restoreBin, err := findTool(binDir, "pg_restore")
	if err != nil {
		return err
	}
	// Older CLI exports used --no-acl. Removing that flag on restore cannot
	// recover the missing grants. Refuse these before changing the target.
	list, err := run(ctx, Command{Name: restoreBin, Args: []string{"--list", "--verbose", file}})
	if err != nil {
		return err
	}
	if !archiveHasACL(list) {
		return errors.New("backup has no ACL metadata; re-export from the trusted original database with owners and grants preserved, or recover its full cold backup")
	}
	psqlBin, err := findTool(binDir, "psql")
	if err != nil {
		return err
	}
	// --clean replaces views with placeholders that need the ERP's own types and
	// roles, so a whole-ERP archive fails on an empty database (#204).
	if archiveHasTable(list, "public", "erp_schema_migrations") {
		tables, err := tableNames(ctx, psqlBin, ep, run)
		if err != nil {
			return err
		}
		if !slices.Contains(tables, "public.erp_schema_migrations") {
			return errors.New("restore target is not an initialized obserp database; start the same obserp release on it first, then restore. The target was not changed")
		}
	}
	var listFile string
	if ordered := orderPartitionConstraints(list); ordered != nil {
		staging, err := bundle.BackupStagingDir()
		if err != nil {
			return errors.New("could not create private restore staging")
		}
		defer func() { result = errors.Join(result, removeBackupStaging(staging)) }()
		listFile = filepath.Join(staging, "restore.list")
		if err := os.WriteFile(listFile, ordered, 0o600); err != nil {
			return errors.New("could not stage archive restore order")
		}
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return errors.New("could not allocate a private recovery role; restore has not started")
	}
	role := recoveryRolePrefix + hex.EncodeToString(nonce[:])
	cmd, err := backupRestoreArgs(restoreBin, ep, file, role, listFile)
	if err != nil {
		return err
	}
	create, err := recoveryRoleArgs(psqlBin, ep, role, false)
	if err != nil {
		return err
	}
	cleanup, err := recoveryRoleArgs(psqlBin, ep, role, true)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("restore has not started: %w", err)
	}
	// The fresh role has no default ACLs, unlike either the administrator or an
	// archived owner. SET ROLE (not session authorization) still lets the archive
	// restore its original owners. Archives remain trusted administrator SQL.
	_, createErr := run(ctx, create)
	// Even a failed/cancelled allocation may have committed on the server. The
	// transactional role comment lets cleanup recognize only our own allocation.
	var restoreErr error
	if createErr == nil {
		if err := ctx.Err(); err != nil {
			restoreErr = fmt.Errorf("restore has not started: %w", err)
		} else if out, err := run(ctx, cmd); err != nil {
			if bytes.Contains(out, []byte("max_locks_per_transaction")) {
				restoreErr = fmt.Errorf("backup restore needs more locks than this PostgreSQL allows and was rolled back; restart obserp (its PostgreSQL starts with max_locks_per_transaction=512) or raise that setting on this server, then retry: %w", err)
			} else {
				restoreErr = fmt.Errorf("backup restore failed; transaction outcome is unconfirmed, inspect the target before retrying: %w", errors.Join(err, ctx.Err()))
			}
		}
	}
	// Never let request cancellation skip cleanup or leave it unbounded. Use the
	// original administrator credentials, not the temporary restore role.
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	_, cleanupErr := run(cleanupCtx, cleanup)
	if createErr != nil {
		err = fmt.Errorf("could not allocate an administrator-only recovery role; restore has not started: %w", errors.Join(createErr, ctx.Err()))
	} else {
		err = restoreErr
	}
	if cleanupErr != nil {
		cleanupErr = fmt.Errorf("recovery role %s cleanup failed; administrator cleanup is required: %w", role, cleanupErr)
		if err == nil {
			return fmt.Errorf("backup restore committed, but %w", cleanupErr)
		}
		return errors.Join(err, cleanupErr)
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(stdout, "restored backup into %s\n", ep.Label())
	return err
}

func archiveHasACL(list []byte) bool {
	for line := range bytes.Lines(list) {
		index := 0
		for field := range bytes.FieldsSeq(line) {
			if index == 0 && !bytes.HasSuffix(field, []byte(";")) {
				break
			}
			if index == 3 {
				if bytes.Equal(field, []byte("ACL")) {
					return true
				}
				if !bytes.Equal(field, []byte("DEFAULT")) {
					break
				}
			}
			if index == 4 {
				if bytes.Equal(field, []byte("ACL")) {
					return true
				}
				break
			}
			index++
		}
	}
	return false
}

// archiveHasTable reports a "TABLE schema name" entry in pg_restore --list.
func archiveHasTable(list []byte, schema, table string) bool {
	for line := range bytes.Lines(list) {
		f := bytes.Fields(line)
		if len(f) >= 6 && bytes.HasSuffix(f[0], []byte(";")) && string(f[3]) == "TABLE" && string(f[4]) == schema && string(f[5]) == table {
			return true
		}
	}
	return false
}

// Recovery is not generic cutover: the native roles already exist and ownership
// and grants must survive. Missing roles or failed grants abort the transaction.
func backupDumpArgs(bin string, ep Endpoint, file string) (Command, error) {
	if err := allowBin(bin, "pg_dump"); err != nil {
		return Command{}, err
	}
	if err := ep.validate(); err != nil {
		return Command{}, err
	}
	if err := safeDumpPath(file); err != nil {
		return Command{}, err
	}
	return Command{Name: bin, Args: []string{
		"--format=custom",
		"--no-password",
		"--host=" + ep.Host,
		"--port=" + strconv.Itoa(ep.Port),
		"--username=" + ep.User,
		"--dbname=" + ep.Database,
		"--file=" + file,
	}}, nil
}

func backupRestoreArgs(bin string, ep Endpoint, file, role, listFile string) (Command, error) {
	if err := allowBin(bin, "pg_restore"); err != nil {
		return Command{}, err
	}
	if err := ep.validate(); err != nil {
		return Command{}, err
	}
	if err := safeDumpPath(file); err != nil {
		return Command{}, err
	}
	if !validRecoveryRole(role) {
		return Command{}, errors.New("refusing recovery role")
	}
	args := []string{
		"--no-password",
		"--clean",
		"--if-exists",
		"--exit-on-error",
		"--single-transaction",
		"--role=" + role,
		"--host=" + ep.Host,
		"--port=" + strconv.Itoa(ep.Port),
		"--username=" + ep.User,
		"--dbname=" + ep.Database,
	}
	if listFile != "" {
		if !filepath.IsAbs(listFile) || filepath.Clean(listFile) != listFile ||
			filepath.Base(listFile) != "restore.list" || strings.ContainsAny(listFile, "\x00\r\n") {
			return Command{}, errors.New("refusing archive restore list")
		}
		args = append(args, "--use-list="+listFile)
	}
	return Command{Name: bin, Args: append(args, file)}, nil
}

const recoveryRolePrefix = "bbn_recovery_"

func validRecoveryRole(role string) bool {
	nonce, ok := strings.CutPrefix(role, recoveryRolePrefix)
	if !ok || len(nonce) != 32 {
		return false
	}
	for _, c := range nonce {
		if !('0' <= c && c <= '9') && !('a' <= c && c <= 'f') {
			return false
		}
	}
	return true
}

func recoveryRoleArgs(bin string, ep Endpoint, role string, cleanup bool) (Command, error) {
	if err := allowBin(bin, "psql"); err != nil {
		return Command{}, err
	}
	if err := ep.validate(); err != nil {
		return Command{}, err
	}
	if !validRecoveryRole(role) {
		return Command{}, errors.New("refusing recovery role")
	}
	identifier := `"` + strings.ReplaceAll(role, `"`, `""`) + `"`
	sql := "BEGIN; CREATE ROLE " + identifier + " NOLOGIN SUPERUSER; COMMENT ON ROLE " + identifier + " IS '" + role + "'; COMMIT;"
	if cleanup {
		// REASSIGN handles extensions and objects without an archive OWNER entry.
		// The marker is created atomically with the role; a failed allocation must
		// never remove a pre-existing role, even in the event of a name collision.
		sql = "DO $recovery$ BEGIN IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = '" + role + "') THEN " +
			"IF (SELECT shobj_description(oid, 'pg_authid') FROM pg_roles WHERE rolname = '" + role + "') IS DISTINCT FROM '" + role + "' THEN " +
			"RAISE EXCEPTION 'refusing cleanup of an unrelated recovery role'; END IF; " +
			"EXECUTE 'REASSIGN OWNED BY " + identifier + " TO CURRENT_USER'; " +
			"EXECUTE 'DROP ROLE " + identifier + "'; END IF; END; $recovery$;"
	}
	return Command{Name: bin, Args: []string{
		"--no-password",
		"--no-psqlrc",
		"--set=ON_ERROR_STOP=1",
		"--host=" + ep.Host,
		"--port=" + strconv.Itoa(ep.Port),
		"--username=" + ep.User,
		"--dbname=" + ep.Database,
		"--command=" + sql,
	}}, nil
}

func allowRecoveryRoleCommand(cmd Command, ep Endpoint) error {
	sql, ok := strings.CutPrefix(cmd.Args[len(cmd.Args)-1], "--command=")
	if !ok {
		return errors.New("refusing postgres tool")
	}
	start := strings.Index(sql, recoveryRolePrefix)
	if start < 0 || len(sql)-start < len(recoveryRolePrefix)+32 {
		return errors.New("refusing postgres tool")
	}
	role := sql[start : start+len(recoveryRolePrefix)+32]
	for _, cleanup := range []bool{false, true} {
		want, err := recoveryRoleArgs(cmd.Name, ep, role, cleanup)
		if err != nil {
			return err
		}
		if sameCommand(cmd, want) == nil {
			return nil
		}
	}
	return errors.New("refusing postgres tool")
}

func safeBackupDir(path string) error {
	if path == "" || strings.ContainsAny(path, "\x00\r\n $`|&;<>*?\"'=") {
		return errors.New("backup folder is not a local directory")
	}
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return errors.New("backup folder is not a local directory")
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return errors.New("backup folder is not a local directory")
	}
	return nil
}

func writeChecksum(dumpPath string) error {
	sum, err := fileSHA256(dumpPath)
	if err != nil {
		return errors.New("backup checksum could not be written")
	}
	parent := filepath.Dir(dumpPath)
	root, err := os.OpenRoot(parent)
	if err != nil {
		return errors.New("backup checksum could not be written")
	}
	defer root.Close()
	side, err := root.OpenFile(filepath.Base(dumpPath)+".sha256", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return errors.New("backup checksum could not be written")
	}
	_, err = fmt.Fprintf(side, "%s  %s\n", sum, filepath.Base(dumpPath))
	closeErr := side.Close()
	if err != nil || closeErr != nil {
		_ = root.Remove(filepath.Base(dumpPath) + ".sha256")
		return errors.New("backup checksum could not be written")
	}
	return nil
}

func verifyChecksum(dumpPath string) error {
	if err := safeBackupPath(dumpPath); err != nil {
		return err
	}
	parent := filepath.Dir(dumpPath)
	root, err := os.OpenRoot(parent)
	if err != nil {
		return errors.New("backup checksum is missing")
	}
	defer root.Close()
	side, err := root.Open(filepath.Base(dumpPath) + ".sha256")
	if err != nil {
		return errors.New("backup checksum is missing")
	}
	defer side.Close()
	body, err := io.ReadAll(io.LimitReader(side, 256))
	if err != nil {
		return errors.New("backup checksum does not match")
	}
	line := strings.TrimSuffix(string(body), "\n")
	if strings.Contains(line, "\n") {
		return errors.New("backup checksum does not match")
	}
	hexPart, name, ok := strings.Cut(line, "  ")
	if !ok || name != filepath.Base(dumpPath) || len(hexPart) != 64 {
		return errors.New("backup checksum does not match")
	}
	sum, err := fileSHA256(dumpPath)
	if err != nil {
		return errors.New("backup checksum does not match")
	}
	if subtle.ConstantTimeCompare([]byte(hexPart), []byte(sum)) != 1 {
		return errors.New("backup checksum does not match")
	}
	return nil
}

func fileSHA256(dumpPath string) (string, error) {
	parent := filepath.Dir(dumpPath)
	root, err := os.OpenRoot(parent)
	if err != nil {
		return "", err
	}
	defer root.Close()
	file, err := root.Open(filepath.Base(dumpPath))
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func safeBackupPath(file string) error {
	return safeDumpPath(strings.TrimSuffix(file, ".age"))
}

func decryptedBackup(file, passphrase string) (string, func() error, error) {
	dir, err := bundle.BackupStagingDir()
	if err != nil {
		return "", nil, errors.New("could not create private restore staging")
	}
	cleanup := func() error { return removeBackupStaging(dir) }
	source, err := os.Open(file)
	if err != nil {
		return "", nil, errors.Join(backupcrypto.ErrAuthentication, cleanup())
	}
	defer source.Close()
	staged := filepath.Join(dir, "restore.dump")
	output, err := os.OpenFile(staged, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", nil, errors.Join(errors.New("could not create private restore staging"), cleanup())
	}
	err = backupcrypto.Decrypt(output, source, passphrase)
	closeErr := output.Close()
	if err != nil || closeErr != nil {
		return "", nil, errors.Join(backupcrypto.ErrAuthentication, cleanup())
	}
	return staged, cleanup, nil
}

func readBackupPassphrase(stdin, confirm bool) (string, error) {
	if stdin {
		body, err := io.ReadAll(io.LimitReader(os.Stdin, 1027))
		if err != nil {
			return "", errors.New("could not read backup passphrase")
		}
		passphrase := strings.TrimSuffix(strings.TrimSuffix(string(body), "\n"), "\r")
		if err := backupcrypto.ValidatePassphrase(passphrase); err != nil {
			return "", err
		}
		return passphrase, nil
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return "", errors.New("backup requires an interactive terminal or --passphrase-stdin")
	}
	read := func(prompt string) (string, error) {
		if _, err := fmt.Fprint(os.Stderr, prompt); err != nil {
			return "", err
		}
		body, err := term.ReadPassword(int(os.Stdin.Fd()))
		_, _ = fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", errors.New("could not read backup passphrase")
		}
		return string(body), nil
	}
	passphrase, err := read("Backup passphrase: ")
	if err != nil {
		return "", err
	}
	if confirm {
		repeated, err := read("Repeat backup passphrase: ")
		if err != nil {
			return "", err
		}
		if passphrase != repeated {
			return "", errors.New("backup passphrases do not match")
		}
	}
	return passphrase, backupcrypto.ValidatePassphrase(passphrase)
}

func removeBackupStaging(dir string) error {
	if err := os.RemoveAll(dir); err != nil {
		return errors.New("private plaintext backup staging cleanup failed; operator cleanup is required")
	}
	return nil
}
