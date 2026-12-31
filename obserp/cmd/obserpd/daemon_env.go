package main

import (
	"os"

	"github.com/Boom-Vitt/obserp/internal/bundle"
)

// daemonEnv holds the environment settings the daemon reads, taken once when it is built. The
// process environment does not change after start-up, so this reads the same values the daemon
// used to look up on each request; tests set the fields instead of the environment. Values stay
// raw: each use site parses them as before.
type daemonEnv struct {
	SurfaceMode            string              // OBSERP_SURFACE_MODE
	Hospital               string              // OBSERP_HOSPITAL
	DatabaseURL            string              // OBSERP_DATABASE_URL
	AuthDatabaseURL        string              // OBSERP_AUTH_DATABASE_URL
	ListenDatabaseURL      string              // OBSERP_LISTEN_DATABASE_URL
	PublicOrigin           string              // OBSERP_PUBLIC_ORIGIN
	AllowSignup            string              // OBSERP_ALLOW_SIGNUP
	MFAOptional            string              // OBSERP_MFA_OPTIONAL
	InboxKey               string              // OBSERP_INBOX_KEY
	TailscaleCLI           bundle.TailscaleCLI // OBSERP_TAILSCALE_CLI
	FixtureDataFactoryHome string              // OBSERPD_FIXTURE_DATA_FACTORY_HOME
	AIProvider             string              // AI_PROVIDER
	AIBaseURL              string              // AI_BASE_URL
	AIModel                string              // AI_MODEL
	MLXHost                string              // MLX_HOST
	MLXCtxSize             string              // MLX_CTX_SIZE
	PromptBudget           string              // OBSERP_AI_PROMPT_BUDGET
	PromptLayout           string              // OBSERP_AI_PROMPT_LAYOUT
	KBGraph                string              // OBSERP_KB_GRAPH
	KBEval                 string              // OBSERP_KB_EVAL
	KBNeighbourRead        string              // OBSERP_KB_NEIGHBOUR_READ
	HospitalDemo           string              // Injected by synthetic tests only.
	PrefixReuse            string              // OBSERP_AI_PREFIX_REUSE
	AIThinking             string              // OBSERP_AI_THINKING
}

func daemonEnvFromProcess() daemonEnv {
	return daemonEnv{
		SurfaceMode:            os.Getenv("OBSERP_SURFACE_MODE"),
		Hospital:               os.Getenv("OBSERP_HOSPITAL"),
		DatabaseURL:            os.Getenv("OBSERP_DATABASE_URL"),
		AuthDatabaseURL:        os.Getenv("OBSERP_AUTH_DATABASE_URL"),
		ListenDatabaseURL:      os.Getenv("OBSERP_LISTEN_DATABASE_URL"),
		PublicOrigin:           os.Getenv("OBSERP_PUBLIC_ORIGIN"),
		AllowSignup:            os.Getenv("OBSERP_ALLOW_SIGNUP"),
		MFAOptional:            os.Getenv("OBSERP_MFA_OPTIONAL"),
		InboxKey:               os.Getenv("OBSERP_INBOX_KEY"),
		TailscaleCLI:           bundle.TailscaleCLI(os.Getenv("OBSERP_TAILSCALE_CLI")),
		FixtureDataFactoryHome: os.Getenv("OBSERPD_FIXTURE_DATA_FACTORY_HOME"),
		AIProvider:             os.Getenv("AI_PROVIDER"),
		AIBaseURL:              os.Getenv("AI_BASE_URL"),
		AIModel:                os.Getenv("AI_MODEL"),
		MLXHost:                os.Getenv("MLX_HOST"),
		MLXCtxSize:             os.Getenv("MLX_CTX_SIZE"),
		PromptBudget:           os.Getenv("OBSERP_AI_PROMPT_BUDGET"),
		PromptLayout:           os.Getenv("OBSERP_AI_PROMPT_LAYOUT"),
		KBGraph:                os.Getenv("OBSERP_KB_GRAPH"),
		KBEval:                 os.Getenv("OBSERP_KB_EVAL"),
		KBNeighbourRead:        os.Getenv("OBSERP_KB_NEIGHBOUR_READ"),
		PrefixReuse:            os.Getenv("OBSERP_AI_PREFIX_REUSE"),
		AIThinking:             os.Getenv("OBSERP_AI_THINKING"),
	}
}

// readProcessEnv fills a daemonConfig without Env. Tests point it at a snapshot taken before any
// test runs, so a parallel test never sees another test's temporary environment.
var readProcessEnv = daemonEnvFromProcess
