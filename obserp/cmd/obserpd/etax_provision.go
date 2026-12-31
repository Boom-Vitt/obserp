package main

import (
	"cmp"
	"errors"
	"flag"
	"runtime"
	"strings"

	"github.com/Boom-Vitt/obserp/internal/bundle"
)

// Never attach parser, file, certificate, database or driver errors to this
// diagnostic. They may contain operator configuration or personal data.
var errETaxProvision = errors.New("obserpd: e-Tax provisioning rejected, check deployment, private files, trust and journal")

type eTaxFlags struct {
	path       string
	initialize bool
}

func etaxAvailable() bool {
	return runtime.GOOS == "linux" && (runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64") && !qaFixtures && bundle.LockedSurfaceMode != "harness"
}

func registerETaxFlags(fs *flag.FlagSet) *eTaxFlags {
	opts := &eTaxFlags{}
	if etaxAvailable() {
		fs.StringVar(&opts.path, "etax-config", "", "absolute path to private e-Tax operator configuration")
		fs.BoolVar(&opts.initialize, "etax-initialize", false, "create a new e-Tax journal once, print its ID and exit")
	}
	return opts
}

func (o eTaxFlags) valid(relay bool, extraArgs int) bool {
	if o.path == "" {
		return !o.initialize
	}
	return !relay && extraArgs == 0
}

func allowedETaxServer(cfg daemonConfig, mode string) bool {
	if cfg.Env == nil || mode != "full" || cfg.MemoryFixture || cfg.BlankStore || cfg.MobileMode || cfg.MobileRelayOnly ||
		cfg.FixturePack != "" || cfg.FixtureBootstrapToken != "" || cfg.FixtureTOTPRequired ||
		cfg.HarnessDBPath != "" || cfg.Env.HospitalDemo != "" || cfg.Env.FixtureDataFactoryHome != "" ||
		(cfg.Env.MFAOptional != "" && cfg.Env.MFAOptional != "0") {
		return false
	}
	// Require an explicit PostgreSQL server. Never open a bundled profile.
	for i, pair := range [][2]string{
		{cfg.DatabaseURL, cfg.Env.DatabaseURL},
		{cfg.AuthDatabaseURL, cfg.Env.AuthDatabaseURL},
		{cfg.ListenDatabaseURL, cfg.Env.ListenDatabaseURL},
	} {
		db := cmp.Or(strings.TrimSpace(pair[0]), strings.TrimSpace(pair[1]))
		if db == "" {
			if i == 0 {
				return false
			}
			continue
		}
		pool, err := parseLoopbackPoolConfig(db)
		if err != nil || bundle.ValidatePostgresPoolConfig(pool) != nil {
			return false
		}
	}
	return true
}
