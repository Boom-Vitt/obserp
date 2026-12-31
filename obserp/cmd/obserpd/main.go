// Command obserpd is the unified native Go sovereign daemon for obserp.
// It serves the embedded Cream Ledger Vite SPA with strict CSP nonces,
// CookieVault-backed NativeAuth, tenant-isolated /ws push, 4 native Go ERP module
// RPC prefixes, SyncMesh zstd+CBOR offline sync, CaMeL+ASI04 AI planning,
// encrypted HarnessDB startup in harness surface mode, and PQ-TLS 1.3.
package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	_ "github.com/Boom-Vitt/obserp/internal/envcompat"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Boom-Vitt/obserp/internal/agent"
	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/cas"
	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpcore"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/harnessdb"
	"github.com/Boom-Vitt/obserp/internal/kernel"
	"github.com/Boom-Vitt/obserp/internal/modules/commercial"
	"github.com/Boom-Vitt/obserp/internal/modules/finance"
	"github.com/Boom-Vitt/obserp/internal/modules/ops"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/modules/workspace"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/Boom-Vitt/obserp/internal/policy"
	"github.com/Boom-Vitt/obserp/internal/syncmesh"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type daemonConfig struct {
	ListenAddr            string
	TLSCertPath           string
	TLSKeyPath            string
	TLSCerts              []tls.Certificate
	MemoryFixture         bool
	BlankStore            bool
	FixturePack           string // memory fixture rows: "hospital" or "trading" (default)
	FixturePass           string
	FixtureTOTPRequired   bool // memory fixture applies the installation TOTP policy
	FixtureBootstrapToken string
	etaxConfig            string
	DataDir               string
	SurfaceMode           string
	HarnessDBPath         string
	HarnessKey            []byte
	DatabaseURL           string
	AuthDatabaseURL       string
	ListenDatabaseURL     string
	AllowedHosts          []string
	AllowedOrigins        []string
	CookieMasterKey       []byte
	JWTSecret             []byte
	OIDCVerify            *nativeauth.OIDCVerifyConfig
	Now                   func() time.Time
	ModelID               string
	MobileMode            bool
	MobileRelayOnly       bool // server-linked mobile relay: serve SPA + /api/mobile/* without local DB/Argon2id/fixtures
	MainServerOrigin      string
	TailscaleAIOrigin     string
	DataFactoryDir        string
	DataFactorySourceHome string
	AdvisorArXivURL       string
	AdvisorHFURL          string
	tailnetHTTPClient     *http.Client
	Env                   *daemonEnv // nil reads the process environment once, here at build
	ConfigureRoutes       func(rt *daemonRuntime, authH *authHandlers, routes map[string]http.Handler)
}

type daemonRuntime struct {
	jpegMu            sync.Mutex
	preparedJPEGs     [32]preparedJPEG
	attachmentScanner attachmentScannerFunc
	photoReviewer     func(context.Context, erpwire.Actor, []byte, bool) (photoReview, error)
	tts               speechWorker
	synthesizeSpeech  func(context.Context, speechRequest) ([]byte, error)

	server                  *kernel.Server
	wsBus                   *kernel.WSBus
	vault                   *kernel.CookieVault
	authSvc                 *nativeauth.Service
	authStore               nativeauth.AuthStore
	memAuth                 *memoryAuthStore
	memERP                  *memoryERPStore
	seededFixture           bool
	erpStore                erpwire.Store
	erpParity               *erpParityAPI
	dynamicORM              *dynamicORMAPI
	actorResolver           rpcutil.ActorResolver
	harnessDB               *harnessdb.DB
	lastAnswer              atomic.Pointer[answerStat] // the Home's engine row
	factoryMu               sync.Mutex
	summaryRolls            sync.WaitGroup // background rolling-summary updates; tests wait on it
	summaryGate             summaryGate    // holds rolls back while a chat is in flight
	intentExecutor          *syncmesh.IntentExecutor
	slotRouter              *agent.SlotRouter
	appPool                 *pgxpool.Pool
	authPool                *pgxpool.Pool
	surfaceMode             string
	mobileMode              bool
	dataDir                 string
	listenOrigin            string
	env                     daemonEnv
	aiOriginMu              sync.RWMutex
	tailscaleAIOrigin       string
	tailnetHTTPClient       *http.Client
	now                     func() time.Time
	brandMu                 sync.RWMutex
	brandLogos              map[string]storedBrandLogo
	pairMu                  sync.Mutex
	pairTokens              map[string]pendingPairToken
	memDevices              map[string][]pairedDeviceRecord
	syncMu                  sync.RWMutex
	syncDevices             map[string]syncmesh.EnrolledDevice
	syncSeq                 uint64
	inboxMu                 sync.Mutex
	inboxKey                []byte
	inboxPicks              map[string]pendingMetaPagePick
	memInbox                *memoryInboxStore
	metaGraphBaseURL        string
	metaOAuthBaseURL        string
	metaHTTPClient          *http.Client
	aiMu                    sync.Mutex
	chatOCRInFlight         sync.Map // one scan per uploader and stored file
	rolePlans               rolePlanCache
	queryEmbeddings         queryEmbeddingCache
	erpSummaries            erpSummaryCache
	asrSeats                aiQueue // speech clips wait here for whisper, first come first served
	aiDownloads             map[string]*hfDownloadJob
	aiRemoving              map[string]struct{} // guarded by aiMu: model ids whose files a delete is removing
	onModelRemoval          func(id string)     // test hook: a delete has cancelled the pull and is about to remove files
	aiStarting              string              // guarded by aiMu: lower-case id a manual start has reserved
	onRuntimeStarting       func(id string)     // test hook: a manual start is about to stop the working runtime
	aiManaged               *managedAIRuntime
	aiChatLock              io.Closer // Mac-wide chat model lock while this daemon runs a server, guarded by aiMu
	aiStartMu               sync.Mutex
	aiAutoDisabled          bool                         // guarded by aiStartMu
	aiLifetime              context.Context              // owned by this desktop daemon
	aiInUse                 atomic.Int32                 // requests and tasks holding the managed chat server
	aiHolders               map[<-chan struct{}]struct{} // guarded by aiMu: the holders counted in aiInUse
	aiSeats                 aiQueue                      // turns wait here for a seat on the chat server (D5)
	aiLastUse               atomic.Int64                 // unix ns when the last holder finished
	memoryPressureFn        func() int                   // test override for memoryPressureLevel
	chatPingInterval        time.Duration                // test override for SSE heartbeats
	streamStallTimeout      time.Duration                // test override for upstream silence
	interactiveEmbedTimeout time.Duration                // test override for interactiveMLXEmbedTimeout
	rerankTimeout           time.Duration                // test override for mlxRerankTimeout
	mlxEmbedFn              func(ctx context.Context, modelDir string, texts []string) ([][]float32, error)
	mlxRerankFn             func(ctx context.Context, modelDir, query string, docs []string) ([]float64, error)
	hfBaseURL               string
	hfHTTPClient            *http.Client
	dataFactoryMu           sync.Mutex
	dataFactoryRuns         []memDataFactoryRun
	dataFactory             *datafactory.Store
	dataFactoryHome         string
	casRoot                 string
	advisorArXivURL         string
	advisorHFURL            string
	dfJobMu                 sync.Mutex
	dfJobWG                 sync.WaitGroup
	dfPipelineRun           bool
	dfPipelineStop          context.CancelFunc
	dfActiveOrg             string
	dfLearnQueue            []knowledgeLearnReq
	dfMemoryRetryTimer      *time.Timer
	dfMemoryRetryOrg        string
	dfClosed                bool
	dfActorCreds            map[string]knowledgeActorCred
	dfStartupRetried        map[string]bool
	knowledgeOCR            datafactory.PageOCRFunc // test override for knowledge page OCR
	knowledgeUpsertErr      error                   // test override for knowledge note DB errors
	knowledgeRetryDelay     time.Duration           // test override for low-memory retry delay
	onKnowledgeEntryDone    func(name string)       // test hook called after an entry finishes processing
	dfTaskCancels           map[string]context.CancelFunc
	remoteHost              remoteHostController
	remoteCacheMu           sync.Mutex
	remoteCacheAt           time.Time
	remoteCacheKey          string
	remoteCacheJPG          []byte
	remoteCacheW            int
	remoteCacheH            int
	remoteCacheMs           int64
	cancelBG                context.CancelFunc
	closeETax               func() error
	kbIndex                 kbIndexState
	tempHarnessDir          string
	tempDataFactoryDir      string
	fixtureNamedStore       bool // OBSERPD_FIXTURE_DATA_FACTORY_HOME named this fixture's store
	inboxPolls              map[string]*popupLogin
}

func (rt *daemonRuntime) Close() {
	if rt == nil {
		return
	}
	rt.cancelHFDownloads()
	if rt.cancelBG != nil {
		rt.cancelBG()
	}
	if rt.closeETax != nil {
		if err := rt.closeETax(); err != nil {
			log.Print("obserpd: e-Tax shutdown needs operator review")
		}
		rt.closeETax = nil
	}
	rt.tts.close()
	rt.kbIndexStop()
	rt.aiStartMu.Lock()
	rt.aiAutoDisabled = true
	rt.stopManagedAIRuntime()
	rt.aiStartMu.Unlock()
	rt.cancelDataFactoryJobs()
	rt.dfJobWG.Wait()
	if rt.dataFactory != nil {
		_ = rt.dataFactory.Close()
	}
	if rt.wsBus != nil {
		rt.wsBus.Close()
	}
	if rt.harnessDB != nil {
		_ = rt.harnessDB.Close()
	}
	if rt.tempHarnessDir != "" {
		_ = os.RemoveAll(rt.tempHarnessDir)
	}
	if rt.tempDataFactoryDir != "" {
		_ = os.RemoveAll(rt.tempDataFactoryDir)
	}
	if rt.authPool != nil && rt.authPool != rt.appPool {
		rt.authPool.Close()
	}
	if rt.appPool != nil {
		rt.appPool.Close()
	}
}

func isLoopbackListenHost(host string) bool {
	trimmed := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(host, "["), "]"))
	if trimmed == "" {
		return false
	}
	if strings.EqualFold(trimmed, "localhost") {
		return true
	}
	ip := net.ParseIP(trimmed)
	return ip != nil && ip.IsLoopback()
}

func validateListenSecurity(listenAddr, tlsCert, tlsKey string, extraCerts []tls.Certificate) (bool, []tls.Certificate, error) {
	host, _, err := net.SplitHostPort(strings.TrimSpace(listenAddr))
	if err != nil {
		return false, nil, fmt.Errorf("invalid -listen address %q: %w", listenAddr, err)
	}
	if (tlsCert == "") != (tlsKey == "") {
		return false, nil, errors.New("both -tls-cert and -tls-key are required when enabling TLS")
	}
	var certs []tls.Certificate
	if tlsCert != "" && tlsKey != "" {
		pair, err := tls.LoadX509KeyPair(tlsCert, tlsKey)
		if err != nil {
			return false, nil, fmt.Errorf("load TLS keypair: %w", err)
		}
		certs = append(certs, pair)
	}
	certs = append(certs, extraCerts...)
	httpsEnabled := len(certs) > 0
	if !isLoopbackListenHost(host) && !httpsEnabled {
		return false, nil, fmt.Errorf("refusing non-loopback -listen address %q without TLS", listenAddr)
	}
	return httpsEnabled, certs, nil
}

func daemonDataFactoryDir(cfg daemonConfig, dataDir string) (root string, temporary bool, err error) {
	home, _ := os.UserHomeDir()
	pgDirs := []string{os.Getenv("OBSERP_DATA"), os.Getenv("OBSERP_PROD_DATA"), os.Getenv("OBSERP_DEV_DATA")}
	if !cfg.MemoryFixture {
		pgDirs = append(pgDirs, dataDir)
	}
	if strings.TrimSpace(cfg.DataFactoryDir) != "" {
		root, err := bundle.ResolveConfiguredDataFactoryDir(home, cfg.DataFactoryDir, pgDirs...)
		return root, false, err
	}
	if !cfg.MemoryFixture {
		root, err := bundle.ResolveDataFactoryHome(home, os.Getenv("DATA_FACTORY_HOME"), pgDirs...)
		return root, false, err
	}
	// Fixtures select only their own override or a new private directory.
	if strings.TrimSpace(cfg.Env.FixtureDataFactoryHome) != "" {
		root, err := bundle.ResolveDataFactoryHome(home, cfg.Env.FixtureDataFactoryHome, pgDirs...)
		return root, false, err
	}
	tmp := os.TempDir()
	if !filepath.IsAbs(tmp) {
		return "", false, errors.New("fixture Data Factory requires an absolute temporary directory")
	}
	root, err = os.MkdirTemp(tmp, "obserpd-fixture-df-*")
	if err != nil {
		return "", false, errors.New("cannot create a private fixture Data Factory directory; check the temporary directory")
	}
	return root, true, nil
}

func buildDaemon(ctx context.Context, cfg daemonConfig, boundAddr string) (*daemonRuntime, error) {
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	if cfg.Env == nil {
		env := readProcessEnv()
		cfg.Env = &env
	}
	surfaceMode := strings.TrimSpace(cfg.SurfaceMode)
	if surfaceMode == "" {
		surfaceMode = strings.TrimSpace(cfg.Env.SurfaceMode)
	}
	if bundle.LockedSurfaceMode != "" {
		surfaceMode = bundle.LockedSurfaceMode // obserp Lite: the build tag picks the surface, never config or env
	}
	if surfaceMode == "" {
		surfaceMode = "full"
	}
	if surfaceMode != "full" && surfaceMode != "harness" {
		return nil, errors.New("OBSERP_SURFACE_MODE must be full or harness")
	}
	if _, err := bundle.CheckHospital(cfg.Env.Hospital); err != nil {
		return nil, err
	}
	if cfg.etaxConfig != "" && (!etaxAvailable() || !allowedETaxServer(cfg, surfaceMode)) {
		return nil, errETaxProvision
	}

	httpsEnabled := len(cfg.TLSCerts) > 0 || (cfg.TLSCertPath != "" && cfg.TLSKeyPath != "")

	ephemeralKeys := cfg.MemoryFixture || cfg.MobileRelayOnly
	cookieKey := cfg.CookieMasterKey
	if len(cookieKey) == 0 {
		var err error
		cookieKey, err = loadOrCreateSecretKey(cfg.DataDir, "cookie_vault.key", ephemeralKeys)
		if err != nil {
			return nil, err
		}
	}
	vault, err := kernel.NewCookieVault(cookieKey, kernel.CookieVaultOptions{
		AccessTokenLive: accessTokenLive,
		Secure:          httpsEnabled,
		Now:             nowFn,
	})
	if err != nil {
		return nil, err
	}

	dataDir := strings.TrimSpace(cfg.DataDir)
	if dataDir == "" && !ephemeralKeys {
		if d, dErr := bundle.DataDir(); dErr == nil {
			dataDir = d
		}
	}
	listenOrigin := ""
	if _, port, err := net.SplitHostPort(strings.TrimSpace(boundAddr)); err == nil && port != "" {
		scheme := "http"
		if httpsEnabled {
			scheme = "https"
		}
		listenOrigin = fmt.Sprintf("%s://127.0.0.1:%s", scheme, port)
	}

	// Server-linked mobile relay forwards /api/*, /auth/*, /oauth/*, /ws, and /healthz to the main
	// server; skip local Argon2id hashing, SQLite HarnessDB, DataFactory recovery, and fixture seeding.
	if cfg.MobileRelayOnly {
		rt := &daemonRuntime{
			vault:             vault,
			surfaceMode:       surfaceMode,
			mobileMode:        true,
			dataDir:           dataDir,
			listenOrigin:      listenOrigin,
			env:               *cfg.Env,
			tailscaleAIOrigin: loadInitialTailscaleAIOrigin(dataDir, cfg.TailscaleAIOrigin),
			tailnetHTTPClient: cfg.tailnetHTTPClient,
			now:               nowFn,
		}
		routes := make(map[string]http.Handler)
		if cfg.ConfigureRoutes != nil {
			cfg.ConfigureRoutes(rt, nil, routes)
		}
		for p, h := range routes {
			routes[p] = sharedUntilOwner(h)
		}
		srv, err := kernel.NewServer(kernel.Config{
			AllowedHosts:   buildAllowedHosts(boundAddr, cfg.AllowedHosts),
			AllowedOrigins: append([]string(nil), cfg.AllowedOrigins...),
			Vault:          vault,
			AllowWSConnect: true,
			NativeRoutes:   routes,
			StaticSPA:      kernel.NewEmbeddedSPAHandler(),
			HTTPS:          httpsEnabled,
			Now:            nowFn,
		})
		if err != nil {
			rt.Close()
			return nil, err
		}
		rt.server = srv
		return rt, nil
	}

	jwtSecret := cfg.JWTSecret
	if len(jwtSecret) == 0 {
		jwtSecret, err = loadJWTSecret(cfg.DataDir, cfg.MemoryFixture)
		if err != nil {
			return nil, err
		}
	}

	rt := &daemonRuntime{
		vault:             vault,
		intentExecutor:    syncmesh.NewIntentExecutor(),
		slotRouter:        agent.NewSlotRouter(16),
		surfaceMode:       surfaceMode,
		mobileMode:        cfg.MobileMode,
		dataDir:           dataDir,
		listenOrigin:      listenOrigin,
		env:               *cfg.Env,
		tailscaleAIOrigin: loadInitialTailscaleAIOrigin(dataDir, cfg.TailscaleAIOrigin),
		tailnetHTTPClient: cfg.tailnetHTTPClient,
		now:               nowFn,
		brandLogos:        make(map[string]storedBrandLogo),
		pairTokens:        make(map[string]pendingPairToken),
		memDevices:        make(map[string][]pairedDeviceRecord),
		syncDevices:       make(map[string]syncmesh.EnrolledDevice),
		inboxPicks:        make(map[string]pendingMetaPagePick),
		memInbox:          newMemoryInboxStore(),
		dfTaskCancels:     make(map[string]context.CancelFunc),
		inboxPolls:        make(map[string]*popupLogin),
	}

	dfDir, temporaryDF, err := daemonDataFactoryDir(cfg, dataDir)
	if err != nil {
		return nil, err
	}
	rt.fixtureNamedStore = cfg.MemoryFixture && !temporaryDF && strings.TrimSpace(cfg.DataFactoryDir) == ""
	if temporaryDF {
		rt.tempDataFactoryDir = dfDir
	}
	rt.dataFactory = datafactory.NewStore(dfDir)
	casRoot := ""
	if strings.TrimSpace(dataDir) != "" {
		casRoot = filepath.Join(dataDir, "cas")
	} else if strings.TrimSpace(dfDir) != "" {
		casRoot = filepath.Join(dfDir, "cas")
	}
	rt.casRoot = casRoot
	if casRoot != "" {
		rt.dataFactory.WithCASRoot(casRoot).WithCASWriter(cas.PutOrgBlob).WithCASPurger(cas.PurgeOrgBlob)
	}
	if err := rt.dataFactory.RecoverInterruptedJobs(ctx); err != nil {
		rt.Close()
		return nil, errors.New("cannot recover Data Factory jobs in the selected store; check directory permissions and storage")
	}
	rt.dataFactory.ReleaseIdleChat = rt.releaseIdleChat
	rt.dataFactory.ReadMedia = rt.screenDataFactoryMedia
	rt.dataFactoryHome = strings.TrimSpace(cfg.DataFactorySourceHome)
	rt.advisorArXivURL = strings.TrimSpace(cfg.AdvisorArXivURL)
	rt.advisorHFURL = strings.TrimSpace(cfg.AdvisorHFURL)
	if cfg.MemoryFixture {
		rt.remoteHost = newSimulatedRemoteHost()
	} else {
		rt.remoteHost = newPlatformRemoteHost()
	}

	if surfaceMode == "harness" {
		hdb, err := openHarnessDB(ctx, cfg)
		if err != nil {
			return nil, err
		}
		rt.harnessDB = hdb
	} else {
		hCfg := cfg
		if hCfg.MemoryFixture && strings.TrimSpace(hCfg.HarnessDBPath) == "" && strings.TrimSpace(hCfg.DataDir) == "" {
			if tmpDir, tmpErr := os.MkdirTemp("", "obserpd-fixture-harness-*"); tmpErr == nil {
				rt.tempHarnessDir = tmpDir
				hCfg.HarnessDBPath = filepath.Join(tmpDir, "memory.sqlite")
			}
		}
		if hdb, hErr := openHarnessDB(ctx, hCfg); hErr == nil {
			rt.harnessDB = hdb
		} else {
			log.Printf("obserpd: encrypted harnessdb optional mirror unavailable (%v)", hErr)
		}
	}

	var (
		resolveOrg         func(context.Context, string, string) string
		resolveOrgInfo     func(context.Context, string, string) (string, string)
		resolveRole        func(context.Context, string, string) erpwire.Role
		resolveInboxAccess func(context.Context, string, string, string) bool
		sessionInboxAccess func(context.Context, string, erpwire.Actor) bool
		provisionWorkspace func(context.Context, string, string, string, string, string) (string, error)
		listenDB           *pgx.ConnConfig
	)

	if cfg.MemoryFixture {
		passPlain := cfg.FixturePass
		var passHash string
		if passPlain != "" {
			passHash, err = nativeauth.HashPasswordArgon2id(passPlain)
			if err != nil {
				rt.Close()
				return nil, err
			}
		}
		var memAuth *memoryAuthStore
		if cfg.MobileMode && cfg.BlankStore {
			// Preserve local record ownership across upgrades, without provisioning QA staff or clinic access.
			memAuth = newMemoryAuthStore("")
			memAuth.users[fixtureUserID] = nativeauth.UserRecord{ID: fixtureUserID, Email: localOwnerEmail, EncryptedPass: passHash}
			memAuth.SetMembership(fixtureMembership{UserID: fixtureUserID, OrgID: fixtureOrgID, OrgName: "obserp Workspace", Role: erpwire.Owner, Permissions: newWorkspaceOwnerPermissions()})
		} else {
			memAuth = newMemoryAuthStore(passHash)
		}
		var memERP *memoryERPStore
		if cfg.BlankStore {
			persistPath := ""
			if dataDir != "" {
				persistPath = filepath.Join(dataDir, "erp_data.json")
			}
			memERP = newBlankMemoryERPStore(memAuth, persistPath)
		} else {
			persistPath := ""
			if dataDir != "" {
				persistPath = filepath.Join(dataDir, "fixture_ai_data.json")
			}
			memERP = newMemoryERPStoreForPack(memAuth, persistPath, cfg.FixturePack)
			addFixtureKBUsers(memAuth, passHash)
			addFixtureKBStaff(memAuth, passHash)
		}
		rt.memAuth = memAuth
		rt.memERP = memERP
		rt.seededFixture = !cfg.BlankStore
		authenticator, err := erpcore.NewAuthenticator(erpcore.AuthConfig{
			CookieName:  vault.Name(),
			JWTSecret:   jwtSecret,
			MFAOptional: rt.env.MFAOptional == "1",
			Now:         nowFn,
		})
		if err != nil {
			rt.Close()
			return nil, err
		}
		rt.authStore = memAuth
		rt.erpStore = summaryInvalidatingStore{memERP, &rt.erpSummaries}
		rt.actorResolver = newMemoryActorResolver(authenticator, memAuth, nowFn)
		resolveOrgInfo = func(_ context.Context, accessToken, _ string) (string, string) {
			id, err := authenticator.VerifyToken(context.Background(), accessToken)
			if err != nil {
				return "", ""
			}
			mem, ok := memAuth.membership(id.UserID)
			if !ok {
				return "", ""
			}
			return mem.OrgID, mem.OrgName
		}
		resolveOrg = func(reqCtx context.Context, accessToken, preferredOrgID string) string {
			orgID, _ := resolveOrgInfo(reqCtx, accessToken, preferredOrgID)
			return orgID
		}
		resolveRole = func(_ context.Context, accessToken, _ string) erpwire.Role {
			id, err := authenticator.VerifyToken(context.Background(), accessToken)
			if err != nil {
				return ""
			}
			mem, ok := memAuth.membership(id.UserID)
			if !ok {
				return ""
			}
			return mem.Role
		}
		inboxAllowed := func(role erpwire.Role, orgID, userID string) bool {
			return isInboxAgentRole(role) && (rt.memInbox == nil || !rt.memInbox.isAccessDenied(orgID, userID))
		}
		sessionInboxAccess = func(_ context.Context, _ string, actor erpwire.Actor) bool {
			return inboxAllowed(actor.Role(), actor.OrgID(), actor.UserID())
		}
		resolveInboxAccess = func(_ context.Context, accessToken, _, _ string) bool {
			id, err := authenticator.VerifyToken(context.Background(), accessToken)
			if err != nil {
				return false
			}
			mem, ok := memAuth.membership(id.UserID)
			if !ok {
				return false
			}
			return inboxAllowed(mem.Role, mem.OrgID, id.UserID)
		}
		requireAdmissionMFA := rt.env.MFAOptional != "1"
		// A blank shared store and an opted-in fixture follow the installation default. The phone's offline store is
		// opened by the native shell's one-time bootstrap token, not a password, and other fixtures stay optional.
		memAuth.SetTOTPRequired(requireAdmissionMFA && ((cfg.BlankStore && !cfg.MobileMode) || cfg.FixtureTOTPRequired))
		provisionWorkspace = func(_ context.Context, userID, _, _, aal, orgName string) (string, error) {
			if requireAdmissionMFA && aal != string(erpwire.AAL2) {
				return "", errors.New("verified account session required for workspace admission")
			}
			if prior, ok := memAuth.membership(userID); ok && prior.OrgID != "" {
				return prior.OrgID, nil
			}
			orgID := uuid.NewString()
			memAuth.SetMembership(fixtureMembership{
				UserID:  userID,
				OrgID:   orgID,
				OrgName: orgName,
				Role:    erpwire.Owner,
				// A new workspace's owner holds what the role catalogue grants on Postgres.
				Permissions: newWorkspaceOwnerPermissions(),
			})
			memERP.EnsureOrg(orgID, orgName)
			return orgID, nil
		}
	} else {
		listenDB, err = parseListenDatabase(cfg)
		if err != nil {
			rt.Close()
			return nil, err
		}
		appPool, authPool, operatorIDs, err := openPostgresPools(ctx, cfg)
		if err != nil {
			rt.Close()
			return nil, err
		}
		rt.appPool = appPool
		rt.authPool = authPool
		pgAuth, err := NewPGAuthStore(authPool)
		if err != nil {
			rt.Close()
			return nil, err
		}
		authenticator, err := erpcore.NewAuthenticator(erpcore.AuthConfig{
			CookieName:  vault.Name(),
			JWTSecret:   jwtSecret,
			MFAOptional: rt.env.MFAOptional == "1",
			Now:         nowFn,
		})
		if err != nil {
			rt.Close()
			return nil, err
		}
		erpStore, err := erpcore.NewStore(ctx, appPool, authenticator, operatorIDs)
		if err != nil {
			rt.Close()
			return nil, err
		}
		rt.authStore = pgAuth
		// Keep the compatibility layer outermost for JoinOpenChat and native catalog reads.
		rt.erpStore = newPGCompatStore(summaryInvalidatingStore{erpStore, &rt.erpSummaries})
		rt.actorResolver = func(r *http.Request) (context.Context, erpwire.Actor, error) {
			if sess, ok := kernel.SessionFromContext(r.Context()); ok {
				reqCopy := *r
				reqCopy.Header = r.Header.Clone()
				reqCopy.Header.Set("Authorization", "Bearer "+sess.AccessToken)
				r = &reqCopy
			}
			actorCtx, actor, err := erpStore.Actor(r)
			if errors.Is(err, erpcore.ErrNoWorkspace) {
				err = erpwire.ErrForbidden
			}
			return actorCtx, actor, err
		}
		resolveOrgInfo = func(reqCtx context.Context, accessToken, preferredOrgID string) (string, string) {
			req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, "/", nil)
			if err != nil {
				return "", ""
			}
			req.Header.Set("Authorization", "Bearer "+accessToken)
			if preferredOrgID != "" {
				req.AddCookie(&http.Cookie{Name: "active_org", Value: preferredOrgID})
			}
			_, actor, err := erpStore.Actor(req)
			if err != nil {
				return "", ""
			}
			return actor.OrgID(), actor.OrgName()
		}
		resolveOrg = func(reqCtx context.Context, accessToken, preferredOrgID string) string {
			orgID, _ := resolveOrgInfo(reqCtx, accessToken, preferredOrgID)
			return orgID
		}
		resolveRole = func(reqCtx context.Context, accessToken, preferredOrgID string) erpwire.Role {
			req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, "/", nil)
			if err != nil {
				return ""
			}
			req.Header.Set("Authorization", "Bearer "+accessToken)
			if preferredOrgID != "" {
				req.AddCookie(&http.Cookie{Name: "active_org", Value: preferredOrgID})
			}
			_, actor, err := erpStore.Actor(req)
			if err != nil {
				return ""
			}
			return actor.Role()
		}
		resolveInboxAccess = func(reqCtx context.Context, accessToken, sessionID, preferredOrgID string) bool {
			req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, "/", nil)
			if err != nil {
				return false
			}
			req.Header.Set("Authorization", "Bearer "+accessToken)
			if preferredOrgID != "" {
				req.AddCookie(&http.Cookie{Name: "active_org", Value: preferredOrgID})
			}
			_, actor, err := erpStore.Actor(req)
			return err == nil && sessionInboxAccess(reqCtx, sessionID, actor)
		}
		sessionInboxAccess = func(reqCtx context.Context, sessionID string, actor erpwire.Actor) bool {
			if !isInboxAgentRole(actor.Role()) {
				return false
			}
			tx, err := appPool.BeginTx(reqCtx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
			if err != nil {
				return false
			}
			defer func() { _ = tx.Rollback(reqCtx) }()
			if err := setInboxAuthClaimsTx(reqCtx, tx, sessionID, actor); err != nil {
				return false
			}
			var allowed bool
			if err := tx.QueryRow(reqCtx, `SELECT COALESCE(private.inbox_access($1::uuid), false)`, actor.OrgID()).Scan(&allowed); err != nil {
				return false
			}
			return allowed
		}
		provisionWorkspace = func(reqCtx context.Context, userID, email, sessionID, aal, orgName string) (string, error) {
			tx, err := appPool.Begin(reqCtx)
			if err != nil {
				return "", err
			}
			defer func() { _ = tx.Rollback(reqCtx) }()
			normAAL := strings.TrimSpace(aal)
			if normAAL == "" {
				normAAL = string(erpwire.AAL1)
			}
			claimsJSON, err := json.Marshal(map[string]any{
				"session_id": sessionID,
				"sub":        userID,
				"role":       "authenticated",
				"email":      email,
				"aal":        normAAL,
			})
			if err != nil {
				return "", err
			}
			if _, err := tx.Exec(reqCtx, "set local role authenticated"); err != nil {
				return "", err
			}
			if _, err := tx.Exec(reqCtx, `select set_config('request.jwt.claims',$1,true), set_config('request.jwt.claim.sub',$2,true), set_config('request.jwt.claim.role','authenticated',true)`, string(claimsJSON), userID); err != nil {
				return "", err
			}
			var orgID string
			// The first account creates one workspace. Reuse its request key if the
			// daemon stopped after the database commit but before clearing the intent.
			if err := tx.QueryRow(reqCtx, `SELECT public.provision_workspace($1, $2::uuid)::text`, orgName, userID).Scan(&orgID); err != nil {
				return "", err
			}
			if err := tx.Commit(reqCtx); err != nil {
				return "", err
			}
			return orgID, nil
		}
	}

	oidcStates := nativeauth.NewOIDCStateStore()
	authSvc, err := nativeauth.NewService(nativeauth.ServiceConfig{
		Store:      rt.authStore,
		HS256Key:   jwtSecret,
		AccessTTL:  15 * time.Minute,
		OIDCStates: oidcStates,
		Now:        nowFn,
	})
	if err != nil {
		rt.Close()
		return nil, err
	}
	rt.authSvc = authSvc

	var srvPtr *kernel.Server
	bindHost := func(rawHost string) (string, bool) {
		if srvPtr != nil {
			return srvPtr.CanonicalHost(rawHost)
		}
		trimmed := strings.ToLower(strings.TrimSpace(rawHost))
		return trimmed, trimmed != ""
	}

	authH, err := newAuthHandlers(authHandlerConfig{
		ResolveActor:       rt.actorResolver,
		SessionInboxAccess: sessionInboxAccess,
		CustomSession:      rt.addCustomSession,
		Svc:                authSvc,
		Store:              rt.authStore,
		Vault:              vault,
		OIDCStates:         oidcStates,
		OIDCVerify:         cfg.OIDCVerify,
		BindHost:           bindHost,
		ResolveOrg:         resolveOrg,
		ResolveOrgInfo:     resolveOrgInfo,
		ResolveRole:        resolveRole,
		ResolveInboxAccess: resolveInboxAccess,
		ProvisionWorkspace: provisionWorkspace,
		HTTPS:              httpsEnabled,
		AccessTTL:          15 * time.Minute,
		Now:                nowFn,
		SurfaceMode:        surfaceMode,
		SignupClosed:       rt.env.AllowSignup == "0",
		Hospital:           rt.hospitalOn(),
	})
	if err != nil {
		rt.Close()
		return nil, err
	}

	rt.wsBus = kernel.NewWSBus(kernel.WSBusOptions{
		CheckOrigin: func(r *http.Request) bool {
			if srvPtr == nil {
				return false
			}
			return srvPtr.CheckOrigin(r)
		},
		Authenticate: func(r *http.Request) (string, string, error) {
			_, actor, err := rt.actorResolver(r)
			if errors.Is(err, erpcore.ErrNoWorkspace) {
				err = erpwire.ErrForbidden
			}
			return actor.OrgID(), actor.UserID(), err
		},
	})

	routes := make(map[string]http.Handler)
	authH.registerRoutes(routes)
	registerGWorkspaceRoutes(ctx, routes, rt)
	routes["/api/health"] = http.HandlerFunc(rt.handleHealth)
	routes["/api/v2/sync/pull"] = http.HandlerFunc(rt.handleSyncPull)
	routes["/api/v2/sync/intent"] = http.HandlerFunc(rt.handleSyncIntent)
	routes["/api/v2/ai/plan"] = http.HandlerFunc(rt.handleAIPlan(cfg.ModelID, nowFn))
	routes["/api/v2/ai/status"] = http.HandlerFunc(rt.handleAIStatus(cfg.ModelID, nowFn))
	// Read at request time, after every route is registered.
	routes["/api/v2/ai/home"] = http.HandlerFunc(rt.handleAIHome(cfg.ModelID, nowFn, func(p string) bool { _, ok := routes[p]; return ok }))
	routes["/api/v2/ai/tailscale"] = http.HandlerFunc(rt.handleAITailscaleConfig(nowFn))
	routes["/api/v2/ai/models"] = http.HandlerFunc(rt.handleAIModels(nowFn))
	routes["/api/v2/ai/models/pull"] = http.HandlerFunc(rt.handleAIModelsPull(nowFn))
	routes["/api/v2/ai/runtime/start"] = http.HandlerFunc(rt.handleAIRuntimeStart(nowFn))
	routes["/api/v2/ai/runtime/stop"] = http.HandlerFunc(rt.handleAIRuntimeStop(nowFn))
	routes["/api/v2/ai/conversations"] = http.HandlerFunc(rt.handleAIConversations(nowFn))
	routes["/api/v2/ai/conversations/fork"] = http.HandlerFunc(rt.handleAIConversationFork(nowFn))
	routes["/api/v2/ai/chat"] = http.HandlerFunc(rt.handleAIChat(cfg.ModelID, nowFn))
	routes["/api/v2/ai/chat/warm"] = http.HandlerFunc(rt.handleAIChatWarm(nowFn))
	routes["/api/v2/ai/queue"] = http.HandlerFunc(rt.handleAIQueue(nowFn))
	routes["/api/v2/ai/voice/speak"] = http.HandlerFunc(rt.handleVoiceSpeak)
	routes["/api/v2/ai/voice/transcribe"] = rt.handleVoiceTranscribe(nowFn, routes)
	routes["/api/v2/ai/memories"] = http.HandlerFunc(rt.handleAIMemories(nowFn))
	routes["/api/v2/ai/memories/forget"] = http.HandlerFunc(rt.handleAIMemoryForget(nowFn))
	routes["/api/v2/ai/bots"] = http.HandlerFunc(rt.handleAIBots(nowFn))
	routes["/api/v2/ai/bots/catalog"] = http.HandlerFunc(rt.handleAIBotsCatalog(nowFn))
	routes["/api/v2/ai/rag/search"] = http.HandlerFunc(rt.handleAIRAGSearch(nowFn))
	routes["/api/v2/ai/rag/index"] = http.HandlerFunc(rt.handleAIRAGIndex(nowFn))
	routes["/api/v2/ai/kb/ask"] = http.HandlerFunc(rt.handleKBAsk(nowFn))
	routes["/api/v2/ai/route"] = http.HandlerFunc(rt.handleAIRoute(nowFn))
	routes["/api/v2/ai/kb/suggestions"] = http.HandlerFunc(rt.handleKBSuggestions(nowFn))
	routes["/api/v2/ai/kb/feedback"] = http.HandlerFunc(rt.handleKBFeedback(nowFn))
	routes["/api/v2/ai/kb/conversations"] = http.HandlerFunc(rt.handleKBConversations(nowFn))
	// Item 72 W15: every KB question route needs kb:ask (ai_kb_manage.go).
	for path, handler := range routes {
		if strings.HasPrefix(path, "/api/v2/ai/kb/") {
			routes[path] = rt.kbRequire("kb:ask", nowFn, handler)
		}
	}
	routes["/api/v2/ai/harness/status"] = http.HandlerFunc(rt.handleAIHarnessStatus(cfg.ModelID, nowFn))
	routes["/api/v2/ai/approvals"] = http.HandlerFunc(rt.handleAIApprovals(nowFn))
	routes["/api/v2/ai/approvals/decide"] = http.HandlerFunc(rt.handleAIApprovalDecide(nowFn))
	for _, path := range []string{"inbox", "inbox/read", "inbox/read-all", "routines", "routines/state", "routines/cancel"} {
		routes["/api/v2/ai/"+path] = rt.handleAIInbox(nowFn, path)
	}
	routes["/api/v2/ai/reminders"] = http.HandlerFunc(rt.handleAIReminders(nowFn))
	routes["/api/v2/ai/reminders/cancel"] = http.HandlerFunc(rt.handleAIReminderCancel(nowFn))
	routes[ocrTemplatesPath] = phiguard.Respond(rt.handleOCRTemplates)
	routes["/api/v2/ai/ocr/engines"] = http.HandlerFunc(rt.handleAIOCREngines(nowFn))
	routes["/api/v2/ai/ocr/scan"] = http.HandlerFunc(rt.handleAIOCRScan(nowFn))
	routes["/api/v2/ai/ocr/history"] = http.HandlerFunc(rt.handleAIOCRHistory(nowFn))
	routes["/api/v2/ai/vision/identify"] = http.HandlerFunc(rt.handleAIVisionIdentify(nowFn))
	routes["/api/v2/ai/knowledge"] = http.HandlerFunc(rt.handleAIKnowledge(nowFn))
	routes["/api/v2/ai/knowledge/search"] = http.HandlerFunc(rt.handleAIKnowledgeSearch(nowFn))
	metrics := rt.handleSpeedFeedback(nowFn)
	for _, path := range []string{"analytics/speed", "analytics/events", "analytics/baselines", "feedback", "feedback/summary", "feedback/survey", "feedback/survey/eligibility"} {
		routes["/api/v2/ai/"+path] = metrics
	}
	factory := rt.handleFactory(nowFn)
	for _, path := range []string{"ingest", "ingest/export", "connectors"} {
		routes["/api/v2/ai/data-factory/"+path] = factory
	}
	routes["/api/v2/ai/data-factory/overview"] = http.HandlerFunc(rt.handleDataFactoryOverview(nowFn))
	routes["/api/v2/ai/data-factory/collect"] = http.HandlerFunc(rt.handleDataFactoryCollect(nowFn))
	routes["/api/v2/ai/data-factory/search"] = http.HandlerFunc(rt.handleDataFactorySearch(nowFn))
	routes["/api/v2/ai/data-factory/session"] = http.HandlerFunc(rt.handleDataFactorySession(nowFn))
	routes["/api/v2/ai/data-factory/import"] = http.HandlerFunc(rt.handleDataFactoryImport(nowFn))
	routes["/api/v2/ai/data-factory/ocr"] = http.HandlerFunc(rt.handleDataFactoryOCR(nowFn))
	routes["/api/v2/ai/data-factory/export"] = http.HandlerFunc(rt.handleDataFactoryExport(nowFn))
	routes["/api/v2/ai/data-factory/download"] = http.HandlerFunc(rt.handleDataFactoryDownload(nowFn))
	routes["/api/v2/ai/data-factory/exclude"] = http.HandlerFunc(rt.handleDataFactoryExclude(nowFn))
	routes["/api/v2/ai/data-factory/log"] = http.HandlerFunc(rt.handleDataFactoryLog(nowFn))
	routes["/api/v2/ai/data-factory/mcp"] = http.HandlerFunc(rt.handleDataFactoryMCP(nowFn))
	routes["/api/v2/ai/data-factory/reveal"] = http.HandlerFunc(rt.handleDataFactoryReveal(nowFn))
	routes["/api/v2/ai/data-factory/advisor"] = http.HandlerFunc(rt.handleDataFactoryAdvisorGet(nowFn))
	routes["/api/v2/ai/data-factory/advisor/analyze"] = http.HandlerFunc(rt.handleDataFactoryAdvisorAnalyze(nowFn))
	routes["/api/v2/ai/data-factory/graph/stats"] = http.HandlerFunc(rt.handleDataFactoryGraphStats(nowFn))
	routes["/api/v2/ai/data-factory/graph/view"] = http.HandlerFunc(rt.handleDataFactoryGraphView(nowFn))
	routes["/api/v2/ai/data-factory/graph/query"] = http.HandlerFunc(rt.handleDataFactoryGraphQuery(nowFn))
	routes["/api/v2/ai/data-factory/pipeline/roots"] = http.HandlerFunc(rt.handleDataFactoryPipelineRoots(nowFn))
	routes["/api/v2/ai/data-factory/pipeline/run"] = http.HandlerFunc(rt.handleDataFactoryPipelineRun(nowFn))
	routes["/api/v2/ai/data-factory/pipeline/status"] = http.HandlerFunc(rt.handleDataFactoryPipelineStatus(nowFn))
	routes["/api/v2/ai/data-factory/tasks"] = http.HandlerFunc(rt.handleDataFactoryTasks(nowFn))
	routes["/api/v2/ai/data-factory/tasks/run"] = http.HandlerFunc(rt.handleDataFactoryTaskRun(nowFn))
	routes["/api/v2/ai/data-factory/tasks/pause"] = http.HandlerFunc(rt.handleDataFactoryTaskPause(nowFn))
	routes["/api/v2/ai/data-factory/roles"] = http.HandlerFunc(rt.handleDataFactoryRoles(nowFn))
	routes["/api/v2/ai/data-factory/roles/dataset"] = http.HandlerFunc(rt.handleDataFactoryRoleDataset(nowFn))
	routes["/api/v2/ai/data-factory/roles/finetune"] = http.HandlerFunc(rt.handleDataFactoryRoleFineTune(nowFn))
	routes["/api/v2/ai/data-factory/roles/feedback"] = http.HandlerFunc(rt.handleDataFactoryRoleFeedback(nowFn))
	routes["/api/v2/ai/data-factory/benchmark"] = http.HandlerFunc(rt.handleDataFactoryBenchmark(nowFn))
	routes["/api/v2/remote/status"] = http.HandlerFunc(rt.handleRemoteStatus(nowFn))
	routes["/api/v2/remote/frame"] = http.HandlerFunc(rt.handleRemoteFrame(nowFn))
	routes["/api/v2/remote/action"] = http.HandlerFunc(rt.handleRemoteAction(nowFn))
	routes["/api/v2/workspace/blueprint"] = http.HandlerFunc(rt.handleWorkspaceBlueprint(nowFn))
	for _, path := range []string{"/api/v2/workspace/accounts", "/api/v2/workspace/custom-roles", "/api/v2/workspace/it-policy", "/api/v2/workspace/it-audit"} {
		routes[path] = rt.handleGovernance(nowFn)
	}
	routes["/api/v2/workspace/brand"] = http.HandlerFunc(rt.handleWorkspaceBrand)
	routes["/api/v2/workspace/brand/logo"] = http.HandlerFunc(rt.handleWorkspaceBrandLogo)
	routes["/api/mobile/phone-address"] = http.HandlerFunc(rt.handlePhoneAddress)
	routes["/api/v2/network/tailscale"] = http.HandlerFunc(rt.handleNetworkTailscale)
	routes["/api/v2/network/tailscale/serve"] = http.HandlerFunc(rt.handleNetworkTailscaleServe)
	routes["/api/v2/network/tailscale/pair"] = http.HandlerFunc(rt.handleNetworkTailscalePair)
	routes["/api/v2/network/tailscale/pair/redeem"] = http.HandlerFunc(rt.handleNetworkTailscalePairRedeem)
	routes["/api/v2/network/tailscale/devices"] = http.HandlerFunc(rt.handleNetworkTailscaleDevices)
	routes["/api/v2/finance/close"] = http.HandlerFunc(rt.handleGLClose)
	routes["/api/v2/commercial/inbox/overview"] = http.HandlerFunc(rt.handleInboxOverview)
	routes["/api/v2/commercial/inbox/thread"] = http.HandlerFunc(rt.handleInboxThread)
	routes["/api/v2/commercial/inbox/meta/config"] = http.HandlerFunc(rt.handleInboxMetaConfig)
	routes["/api/v2/commercial/inbox/meta/authorize"] = http.HandlerFunc(rt.handleInboxMetaAuthorize)
	routes["/oauth/meta/wait"] = http.HandlerFunc(handlePopupWait)
	routes[metaPopupCallback] = http.HandlerFunc(rt.handleMetaPopupCallback)
	routes["/api/v2/commercial/inbox/meta/poll"] = http.HandlerFunc(rt.handleMetaPopupPoll)
	routes["/api/v2/commercial/inbox/meta/complete"] = http.HandlerFunc(rt.handleInboxMetaComplete)
	routes["/api/v2/commercial/inbox/meta/select"] = http.HandlerFunc(rt.handleInboxMetaSelect)
	routes["/api/v2/commercial/inbox/sync"] = http.HandlerFunc(rt.handleInboxSync)
	routes["/api/v2/commercial/inbox/send"] = http.HandlerFunc(rt.handleInboxSend)
	routes["/api/v2/commercial/inbox/command"] = http.HandlerFunc(rt.handleInboxCommand)
	routes["/api/v2/commercial/inbox/meta/webhook"] = http.HandlerFunc(rt.handleInboxMetaWebhook)
	routes["/api/v2/data-factory/runs"] = phiguard.Respond(rt.handleDataFactoryRuns)
	routes["/api/v2/data-factory/dataset"] = phiguard.Respond(rt.handleDataFactoryDataset)
	routes["/api/v2/data-factory/command"] = phiguard.Respond(rt.handleDataFactoryCommand)
	routes["/api/v2/library/categories"] = phiguard.Respond(rt.handleLibraryCategories)
	routes["/api/v2/library/graph"] = phiguard.Respond(rt.handleLibraryGraph)
	routes["/api/v2/library/node"] = phiguard.Respond(rt.handleLibraryNode)
	routes["/api/v2/library/links"] = phiguard.Respond(rt.handleLibraryLinks)
	routes[storageFilesPath] = http.HandlerFunc(rt.handleStorageFiles)
	routes["/api/v2/storage/cas-stats"] = phiguard.Respond(rt.handleStorageCASStats)
	registerHospitalRoutes(routes, rt, cfg.MemoryFixture && !cfg.BlankStore)
	registerERPParityRoutes(routes, rt, cfg.MemoryFixture && !cfg.BlankStore)
	registerLineOARoutes(routes, rt)
	rt.registerWorkflowRoutes(routes, nowFn)
	workPush := rt.registerWorkPush(routes, nowFn)
	registerDynamicORMRoutes(routes, rt, cfg.MemoryFixture && !cfg.BlankStore)
	maybeRegisterFixtureBootstrap(cfg, authH, routes)
	if cfg.ConfigureRoutes != nil {
		cfg.ConfigureRoutes(rt, authH, routes)
	}
	financeHandler := finance.NewHandlerWithChatOCR(rt.erpStore, rt.actorResolver, nowFn, rt.visibleChatOCR)
	if cfg.etaxConfig != "" {
		if rt.appPool == nil || rt.authPool == nil {
			rt.Close()
			return nil, errETaxProvision
		}
		rt.closeETax, err = enableETaxSigning(cfg.etaxConfig, financeHandler)
		if err != nil {
			rt.Close()
			return nil, errETaxProvision
		}
	}
	prefixes := map[string]http.Handler{
		"/api/v2/workspace/accounts/":     rt.handleGovernance(nowFn),
		"/api/v2/workspace/custom-roles/": rt.handleGovernance(nowFn),
		storageFilesPath + "/":            http.HandlerFunc(rt.handleStorageFiles),
		ocrTemplatesPath + "/":            phiguard.Respond(rt.handleOCRTemplates),
		"/api/v2/ai/approvals/":           http.HandlerFunc(rt.handleAIApprovalDecide(nowFn)),
		"/api/v2/ai/bots/":                rt.handleVersionedBot(nowFn),
		"/api/v2/ai/conversations/":       routes["/api/v2/ai/conversations"],
		"/api/v2/ai/kb/conversations/":    rt.kbRequire("kb:ask", nowFn, http.HandlerFunc(rt.handleKBConversation(nowFn))),
		"/api/v2/kb/articles/":            rt.kbRequire("kb:read", nowFn, http.HandlerFunc(rt.handleKBArticle(nowFn))),
		kbManagePrefix:                    http.HandlerFunc(rt.handleKBManage(nowFn)),
		"/api/v2/workspace/":              workspace.NewHandler(rt.erpStore, rt.actorResolver, nowFn).WithFilesRoot(resolveFilesRoot(cfg.DataDir, rt.dataDir)).WithCASRoot(rt.casRoot).WithDriveScanner(rt.scanDriveFile),
		"/api/v2/commercial/":             commercial.NewHandler(rt.erpStore, rt.actorResolver, nowFn),
		"/api/v2/finance/":                financeHandler,
		"/api/v2/ops/":                    ops.NewHandler(rt.erpStore, rt.actorResolver, nowFn),
	}
	prefixes["/api/v2/ai/data-factory/ingest/"] = factory
	prefixes["/api/v2/ai/data-factory/connectors/"] = factory
	prefixes["/api/v2/ai/feedback/backlog/"] = metrics
	// After every route, the test hook included, so nothing added later escapes the gate.
	if surfaceMode == "harness" {
		blockFamilies(harnessBlockedFamilies, harnessBlocked, routes, prefixes)
	} else if !rt.hospitalOn() {
		blockFamilies(hospitalFamilies, hospitalOff, routes, prefixes)
	}
	// Every entry (listener, mobile, internal call, test) reads shared until a handler proves the owner.
	for _, m := range []map[string]http.Handler{routes, prefixes} {
		for p, h := range m {
			m[p] = sharedUntilOwner(h)
		}
	}

	allowedHosts := buildAllowedHosts(boundAddr, cfg.AllowedHosts)
	allowedOrigins := append([]string(nil), cfg.AllowedOrigins...)
	if pubOrigin := strings.TrimSpace(rt.env.PublicOrigin); pubOrigin != "" {
		if validOrigin, oErr := bundle.PublicOrigin(pubOrigin); oErr == nil && validOrigin != "" {
			allowedOrigins = append(allowedOrigins, validOrigin)
			if u, uErr := url.Parse(validOrigin); uErr == nil && u.Host != "" {
				allowedHosts = append(allowedHosts, u.Host)
			}
		}
	}
	if rt.listenOrigin != "" {
		if tsOrigin, tsErr := rt.env.TailscaleCLI.TailnetOrigin(rt.listenOrigin); tsErr == nil && tsOrigin != "" {
			allowedOrigins = append(allowedOrigins, tsOrigin)
			if u, uErr := url.Parse(tsOrigin); uErr == nil && u.Host != "" {
				allowedHosts = append(allowedHosts, u.Host)
			}
		}
	}

	srv, err := kernel.NewServer(kernel.Config{
		AllowedHosts:   allowedHosts,
		AllowedOrigins: allowedOrigins,
		Vault:          vault,
		WSBus:          rt.wsBus,
		NativeRoutes:   routes,
		NativePrefixes: prefixes,
		StaticSPA:      kernel.NewEmbeddedSPAHandler(),
		HTTPS:          httpsEnabled,
		Now:            nowFn,
		Refresh:        authH.refreshSession,
	})
	if err != nil {
		rt.Close()
		return nil, err
	}
	srvPtr = srv
	rt.server = srv

	bgCtx, cancelBG := context.WithCancel(context.Background())
	rt.cancelBG = cancelBG
	if listenDB != nil {
		if err := rt.wsBus.StartPostgresListener(bgCtx, listenDB, ""); err != nil {
			rt.Close()
			return nil, fmt.Errorf("OBSERP_LISTEN_DATABASE_URL: %w", err)
		}
	}
	// A fixture that names its trusted store may also start the managed MLX server from it.
	if !cfg.MobileMode && (!cfg.MemoryFixture || rt.fixtureNamedStore) {
		rt.aiLifetime = bgCtx
		go rt.superviseModelMemory(bgCtx, 2*time.Second, memoryPressureLevel)
	}
	rt.kbIndexStart(bgCtx)
	if rt.appPool != nil {
		if listenDB == nil {
			// Standalone PostgreSQL. Keep the parsed config, including private credentials
			// assigned by the bundle and with pgxpool parameters already consumed.
			listenCfg := rt.appPool.Config().ConnConfig
			go func() { _ = rt.wsBus.ListenPostgres(bgCtx, listenCfg, "") }()
		}
		go rt.runReminderPoller(bgCtx, 30*time.Second)
		go rt.runLateWorkPoller(bgCtx, 30*time.Second)
		if workPush != nil {
			go rt.runWorkPushPoller(bgCtx, workPush, 15*time.Second)
		}
	}
	return rt, nil
}

func buildAllowedHosts(boundAddr string, extra []string) []string {
	hosts := []string{"127.0.0.1", "localhost", "[::1]"}
	if boundAddr != "" {
		hosts = append(hosts, boundAddr)
		if host, port, err := net.SplitHostPort(boundAddr); err == nil && port != "" {
			if isLoopbackListenHost(host) {
				hosts = append(hosts, "127.0.0.1:"+port, "localhost:"+port, "[::1]:"+port)
			} else if host != "" {
				hosts = append(hosts, host, net.JoinHostPort(host, port))
			}
		}
	}
	hosts = append(hosts, extra...)
	return hosts
}

func (rt *daemonRuntime) handleHealth(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodHead) {
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	erpEnabled := rt.surfaceMode != "harness"
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":          true,
		"app":         "boombignose-erp",
		"kernel":      "obserpd",
		"surfaceMode": rt.surfaceMode,
		"erpEnabled":  erpEnabled,
	})
}

func (rt *daemonRuntime) registerSyncDevice(dev syncmesh.EnrolledDevice) error {
	if err := rt.intentExecutor.RegisterDevice(dev); err != nil {
		return err
	}
	rt.syncMu.Lock()
	rt.syncDevices[dev.Scope.OrgID+"|"+dev.Scope.DeviceID] = dev
	rt.syncMu.Unlock()
	return nil
}

type syncPullRequest struct {
	DeviceID string `json:"device_id"`
	Cursor   uint64 `json:"cursor"`
}

func (rt *daemonRuntime) handleSyncPull(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost) {
		return
	}
	now := rt.now().UTC()
	ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, now, "")
	if !ok {
		return
	}
	var req syncPullRequest
	if r.Method == http.MethodPost {
		if err := rpcutil.DecodeJSON(r, 16*1024, &req); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
	} else {
		req.DeviceID = strings.TrimSpace(r.URL.Query().Get("device_id"))
	}
	if strings.TrimSpace(req.DeviceID) == "" {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "device_id_required"})
		return
	}

	scope, enrolled := rt.lookupSyncDevice(ctx, actor, req.DeviceID)
	if !enrolled {
		rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "device_not_enrolled"})
		return
	}

	candidates, tombstones, err := rt.collectSyncCandidates(ctx, actor, now)
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	filtered, err := syncmesh.FilterForDevice(candidates, scope)
	if err != nil {
		rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "sync_firewall_blocked"})
		return
	}

	rt.syncMu.Lock()
	rt.syncSeq++
	seq := rt.syncSeq
	rt.syncMu.Unlock()

	batch := syncmesh.PullChangesBatch{
		Version:        syncmesh.WireVersion,
		OrgID:          actor.OrgID(),
		Cursor:         max(req.Cursor, seq),
		LeaseExpiresAt: now.Add(syncmesh.DefaultLeaseTTL).Unix(),
		Changes:        filtered,
		Tombstones:     tombstones,
	}
	wire, err := syncmesh.EncodeBatch(batch)
	if err != nil {
		rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "sync_encode_failed"})
		return
	}
	w.Header().Set("Content-Type", "application/vnd.obserp.sync+cbor-zstd")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(wire)
}

type syncIntentRequest struct {
	Intent  syncmesh.SignedIntent `json:"intent"`
	Payload json.RawMessage       `json:"payload"`
}

func (rt *daemonRuntime) handleSyncIntent(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodPost) {
		return
	}
	now := rt.now().UTC()
	ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, now, "")
	if !ok {
		return
	}
	var req syncIntentRequest
	if err := rpcutil.DecodeJSON(r, 64*1024, &req); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	if req.Intent.OrgID != actor.OrgID() {
		rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "cross_org_intent_refused"})
		return
	}
	if _, enrolled := rt.lookupSyncDevice(ctx, actor, req.Intent.DeviceID); !enrolled {
		rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "device_not_enrolled"})
		return
	}
	if err := rt.intentExecutor.VerifyAndConsume(req.Intent, req.Payload, now); err != nil {
		status := http.StatusForbidden
		switch {
		case errors.Is(err, syncmesh.ErrNonceReplay):
			status = http.StatusConflict
		case errors.Is(err, syncmesh.ErrInvalidIntent), errors.Is(err, syncmesh.ErrIntentExpired):
			status = http.StatusBadRequest
		}
		rpcutil.WriteJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"intent_id": req.Intent.IntentID,
		"kind":      req.Intent.Kind,
	})
}

func (rt *daemonRuntime) lookupSyncDevice(ctx context.Context, actor erpwire.Actor, deviceID string) (syncmesh.DeviceScope, bool) {
	if rt.appPool == nil {
		rt.syncMu.RLock()
		dev, ok := rt.syncDevices[actor.OrgID()+"|"+deviceID]
		rt.syncMu.RUnlock()
		if ok && !dev.Revoked {
			return dev.Scope, true
		}
		return syncmesh.DeviceScope{}, false
	}
	if rt.erpStore == nil {
		return syncmesh.DeviceScope{}, false
	}
	var sel erpwire.Selection
	err := rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		var txErr error
		sel, txErr = tx.Select(ctx, erpwire.Select{
			Table:   "mobile_sync_devices",
			Columns: []string{"device_id", "org_id", "user_id", "ed25519_public_key", "allowed_branches", "revoked_at"},
			Where: []erpwire.Predicate{
				{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()},
				{Column: "device_id", Op: erpwire.Equal, Value: deviceID},
			},
			Limit: 1,
		})
		return txErr
	})
	if err != nil || len(sel.Rows) == 0 {
		return syncmesh.DeviceScope{}, false
	}
	row := sel.Rows[0]
	if row["revoked_at"] != nil {
		rt.intentExecutor.RevokeDevice(deviceID)
		return syncmesh.DeviceScope{}, false
	}
	pubKey, okKey := parsePGBytea(row["ed25519_public_key"])
	if !okKey || len(pubKey) != 32 {
		return syncmesh.DeviceScope{}, false
	}
	scope := syncmesh.DeviceScope{
		DeviceID:        deviceID,
		OrgID:           actor.OrgID(),
		UserID:          fmt.Sprint(row["user_id"]),
		AllowedBranches: parseStringSlice(row["allowed_branches"]),
	}
	_ = rt.registerSyncDevice(syncmesh.EnrolledDevice{
		Scope:     scope,
		PublicKey: pubKey,
	})
	return scope, true
}

func (rt *daemonRuntime) collectSyncCandidates(ctx context.Context, actor erpwire.Actor, now time.Time) ([]syncmesh.SyncRecord, []syncmesh.CryptoEraseTombstone, error) {
	var records []syncmesh.SyncRecord
	var tombstones []syncmesh.CryptoEraseTombstone
	nowUnix := now.UTC().Unix()
	err := rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		prods, err := tx.Select(ctx, rpcutil.OrgSelect("products", []string{"id", "org_id", "sku", "name", "unit_price_satang", "unit"}, actor, nil, nil, 100, 0, false))
		if err != nil {
			return err
		}
		for _, r := range prods.Rows {
			records = append(records, syncmesh.SyncRecord{
				Entity:    "product",
				ID:        fmt.Sprint(r["id"]),
				OrgID:     actor.OrgID(),
				UpdatedAt: nowUnix,
				Fields: map[string]any{
					"sku":               r["sku"],
					"name":              r["name"],
					"unit_price_satang": r["unit_price_satang"],
					"unit":              r["unit"],
				},
			})
		}
		clients, err := tx.Select(ctx, rpcutil.OrgSelect("clients", []string{"id", "org_id", "name", "email", "phone"}, actor, nil, nil, 100, 0, false))
		if err != nil {
			return err
		}
		for _, r := range clients.Rows {
			records = append(records, syncmesh.SyncRecord{
				Entity:    "customer_card",
				ID:        fmt.Sprint(r["id"]),
				OrgID:     actor.OrgID(),
				UpdatedAt: nowUnix,
				Fields: map[string]any{
					"name":  r["name"],
					"email": r["email"],
					"phone": r["phone"],
				},
			})
		}
		return nil
	})
	return records, tombstones, err
}

type aiPlanAttachment struct {
	Source  string `json:"source"`
	Content string `json:"content"`
}

type aiPlanRequest struct {
	ConversationID    string             `json:"conversation_id"`
	Prompt            string             `json:"prompt"`
	UntrustedData     []aiPlanAttachment `json:"untrusted_data"`
	RequestedTool     string             `json:"requested_tool"`
	OperatorConfirmed bool               `json:"operator_confirmed"`
	RequiresTools     bool               `json:"requires_tools"`
}

var aiToolRegistry = map[string]agent.ToolSpec{
	"search_ledger": {
		Name:        "search_ledger",
		Description: "Read-only Thai general ledger search scoped to active org_id",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"query":{"type":"string"}}}`),
		Capability:  agent.CapReadOnly,
	},
	"post_journal": {
		Name:        "post_journal",
		Description: "Draft a balanced general ledger journal entry in satang integers",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"doc_no":{"type":"string"}}}`),
		Capability:  agent.CapLedgerWrite,
	},
	"save_memory": {
		Name:        "save_memory",
		Description: "Persist an approved non-tainted workspace memory note",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"title":{"type":"string"}}}`),
		Capability:  agent.CapMemoryWrite,
	},
	"send_webhook": {
		Name:        "send_webhook",
		Description: "Send an operator-confirmed webhook notification",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"target":{"type":"string"}}}`),
		Capability:  agent.CapExternalEgress,
	},
	"grant_admin_role": {
		Name:        "grant_admin_role",
		Description: "Modify workspace membership role (owner/admin only)",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"user_id":{"type":"string"}}}`),
		Capability:  agent.CapPrivilegeChange,
	},
}

func (rt *daemonRuntime) handleAIPlan(modelID string, nowFn func() time.Time) http.HandlerFunc {
	if strings.TrimSpace(modelID) == "" {
		modelID = bundle.LocalModel
	}
	return func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodPost) {
			return
		}
		_, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, nowFn(), "")
		if !ok {
			return
		}
		var req aiPlanRequest
		if err := rpcutil.DecodeJSON(r, 64*1024, &req); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		if strings.TrimSpace(req.Prompt) == "" {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "prompt_required"})
			return
		}

		var tracker agent.TaintTracker
		promptSafety := tracker.Ingest(agent.TrustUser, "user_prompt", req.Prompt)
		for _, att := range req.UntrustedData {
			tracker.Ingest(agent.TrustUntrustedData, att.Source, att.Content)
		}
		if !promptSafety.Safe || tracker.InjectionDetected() {
			rpcutil.WriteJSON(w, http.StatusForbidden, map[string]any{
				"error":              "tainted_prompt_rejected",
				"message":            taintedPromptMessage,
				"issues":             promptSafety.Issues,
				"tainted":            tracker.IsTainted(),
				"injection_detected": true,
			})
			return
		}

		if tool := strings.TrimSpace(req.RequestedTool); tool != "" {
			dec := agent.AuthorizeToolCall(agent.ToolCallRequest{
				ToolName:          tool,
				AllowedByRole:     toolAllowedForActor(actor, tool),
				OperatorConfirmed: req.OperatorConfirmed,
			}, aiToolRegistry, &tracker)
			if !dec.Allowed {
				rpcutil.WriteJSON(w, http.StatusForbidden, map[string]any{
					"error":              "tool_authorization_denied",
					"reason":             dec.Reason,
					"tainted":            tracker.IsTainted(),
					"injection_detected": tracker.InjectionDetected(),
				})
				return
			}
		}

		tools := make([]agent.ToolSpec, 0, len(aiToolRegistry))
		authorizedTools := make([]string, 0, len(aiToolRegistry))
		for name, spec := range aiToolRegistry {
			tools = append(tools, spec)
			dec := agent.AuthorizeToolCall(agent.ToolCallRequest{
				ToolName:          name,
				AllowedByRole:     toolAllowedForActor(actor, name),
				OperatorConfirmed: req.OperatorConfirmed,
			}, aiToolRegistry, &tracker)
			if dec.Allowed {
				authorizedTools = append(authorizedTools, name)
			}
		}

		prefix := agent.BuildCanonicalPrefix(agent.PrefixInput{
			SystemPrompt:    "You are obserp's sovereign Thai/English ERP assistant. All amounts use integer satang. Enforce org_id boundaries.",
			Tools:           tools,
			WorkspaceSchema: `{"org_id":"uuid","currency":"THB","unit":"satang"}`,
		})
		convID := strings.TrimSpace(req.ConversationID)
		if convID == "" {
			convID = "default"
		}
		slot := rt.slotRouter.SlotFor(actor.OrgID(), convID, prefix.PrefixHash)
		route := agent.RouteThinkingEffort(req.Prompt, req.RequiresTools || req.RequestedTool != "")
		chatReq := agent.BuildChatRequest(modelID, prefix, slot, route.Effort, nil, req.Prompt, nil)

		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
			"ok":                  true,
			"org_id":              actor.OrgID(),
			"prefix_hash":         prefix.PrefixHash,
			"tool_order":          prefix.ToolOrder,
			"id_slot":             slot,
			"reasoning_effort":    route.Effort,
			"max_thinking_tokens": route.MaxThinkingTokens,
			"skip_llm":            route.SkipLLM,
			"route_reason":        route.Reason,
			"tainted":             tracker.IsTainted(),
			"authorized_tools":    authorizedTools,
			"cache_prompt":        chatReq.CachePrompt,
			"model":               chatReq.Model,
		})
	}
}

func toolAllowedForActor(actor erpwire.Actor, toolName string) bool {
	spec, ok := aiToolRegistry[toolName]
	if !ok {
		return false
	}
	switch spec.Capability {
	case agent.CapReadOnly, agent.CapMemoryWrite:
		return true
	case agent.CapLedgerWrite:
		return erpwire.Can(actor.Role(), "record:write")
	case agent.CapExternalEgress:
		return erpwire.Can(actor.Role(), "agent:manage")
	case agent.CapPrivilegeChange:
		return erpwire.Can(actor.Role(), "team:manage")
	default:
		return false
	}
}

func openHarnessDB(ctx context.Context, cfg daemonConfig) (*harnessdb.DB, error) {
	dbPath := strings.TrimSpace(cfg.HarnessDBPath)
	if dbPath == "" {
		dbPath = strings.TrimSpace(os.Getenv("OBSERPD_HARNESS_DB"))
	}
	if dbPath == "" {
		dataDir := strings.TrimSpace(cfg.DataDir)
		if dataDir == "" {
			if resolved, err := bundle.DataDir(); err == nil {
				dataDir = resolved
			}
		}
		if dataDir == "" {
			dataDir = filepath.Join(os.TempDir(), fmt.Sprintf("obserpd-harness-%d", os.Getpid()))
		}
		dbPath = filepath.Join(dataDir, "harness", "memory.sqlite")
	}
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		return nil, err
	}
	var provider harnessdb.KeyProvider
	if len(cfg.HarnessKey) > 0 {
		provider = harnessdb.StaticKeyProvider{Key: cfg.HarnessKey}
	} else {
		keyDir := filepath.Join(filepath.Dir(dbPath), ".keys")
		provider = harnessdb.FileKeyProvider{Dir: keyDir}
	}
	masterKey, err := provider.LoadOrCreateKey(ctx, "obserp-harness")
	if err != nil {
		return nil, err
	}
	defer clear(masterKey)
	return harnessdb.Open(dbPath, masterKey)
}

func openPostgresPools(ctx context.Context, cfg daemonConfig) (*pgxpool.Pool, *pgxpool.Pool, []string, error) {
	dbURL := strings.TrimSpace(cfg.DatabaseURL)
	if dbURL == "" {
		dbURL = strings.TrimSpace(cfg.Env.DatabaseURL)
	}
	authURL := strings.TrimSpace(cfg.AuthDatabaseURL)
	if authURL == "" {
		authURL = strings.TrimSpace(cfg.Env.AuthDatabaseURL)
	}
	if dbURL != "" {
		appPool, err := openLoopbackPool(ctx, dbURL)
		if err != nil {
			return nil, nil, nil, err
		}
		authPool := appPool
		if authURL != "" && authURL != dbURL {
			authPool, err = openLoopbackPool(ctx, authURL)
			if err != nil {
				appPool.Close()
				return nil, nil, nil, err
			}
		}
		return appPool, authPool, nil, nil
	}

	dataDir := strings.TrimSpace(cfg.DataDir)
	if dataDir == "" {
		var err error
		dataDir, err = bundle.DataDir()
		if err != nil {
			return nil, nil, nil, err
		}
	}
	appPool, err := bundle.OpenApplicationDatabase(ctx, dataDir)
	if err != nil {
		return nil, nil, nil, err
	}
	var operatorIDs []string
	if settings, sErr := bundle.ReadApplicationSettings(dataDir); sErr == nil {
		operatorIDs = settings.OperatorUserIDs
	}

	authPool := appPool
	if authURL != "" {
		authPool, err = openLoopbackPool(ctx, authURL)
		if err != nil {
			appPool.Close()
			return nil, nil, nil, err
		}
	} else if derivedAuth, aErr := openLocalAuthRolePool(ctx, dataDir, appPool.Config().ConnConfig); aErr == nil {
		authPool = derivedAuth
	}
	return appPool, authPool, operatorIDs, nil
}

func parseListenDatabase(cfg daemonConfig) (*pgx.ConnConfig, error) {
	listenURL := strings.TrimSpace(cfg.ListenDatabaseURL)
	if listenURL == "" {
		listenURL = strings.TrimSpace(cfg.Env.ListenDatabaseURL)
	}
	if listenURL == "" {
		return nil, nil
	}
	parsed, err := parseLoopbackPoolConfig(listenURL)
	if err != nil {
		return nil, fmt.Errorf("OBSERP_LISTEN_DATABASE_URL: %w", err)
	}
	return parsed.ConnConfig, nil
}

func parseLoopbackPoolConfig(connStr string) (*pgxpool.Config, error) {
	poolCfg, err := pgxpool.ParseConfig(connStr)
	if err != nil {
		return nil, errors.New("obserpd: invalid local PostgreSQL connection URL")
	}
	for key := range poolCfg.ConnConfig.RuntimeParams {
		if strings.HasPrefix(strings.ToLower(key), "pool_") {
			return nil, errors.New("obserpd: unsupported PostgreSQL pool option")
		}
	}
	if err := confinePostgresConnection(poolCfg.ConnConfig); err != nil {
		return nil, err
	}
	return poolCfg, nil
}

func confinePostgresConnection(cfg *pgx.ConnConfig) error {
	host := cfg.Host
	if !strings.HasPrefix(host, "/") && !isLoopbackListenHost(host) {
		return errors.New("obserpd: refusing non-loopback PostgreSQL host")
	}
	for _, fb := range cfg.Fallbacks {
		if !strings.HasPrefix(fb.Host, "/") && !isLoopbackListenHost(fb.Host) {
			return errors.New("obserpd: refusing non-loopback PostgreSQL host")
		}
	}
	lookup := cfg.LookupFunc
	cfg.LookupFunc = func(ctx context.Context, host string) ([]string, error) {
		addresses, err := lookup(ctx, host)
		if err != nil {
			return nil, err
		}
		for _, addr := range addresses {
			if ip := net.ParseIP(addr); ip == nil || !ip.IsLoopback() {
				return nil, errors.New("obserpd: PostgreSQL host did not resolve to loopback")
			}
		}
		return addresses, nil
	}
	cfg.ConnectTimeout = 5 * time.Second
	return nil
}

func openLoopbackPool(ctx context.Context, connStr string) (*pgxpool.Pool, error) {
	poolCfg, err := parseLoopbackPoolConfig(connStr)
	if err != nil {
		return nil, err
	}
	if err := bundle.ValidatePostgresPoolConfig(poolCfg); err != nil {
		return nil, fmt.Errorf("obserpd: %w", err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, errors.New("obserpd: failed to create PostgreSQL pool")
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, errors.New("obserpd: PostgreSQL ping failed")
	}
	return pool, nil
}

func openLocalAuthRolePool(ctx context.Context, dataDir string, appConn *pgx.ConnConfig) (*pgxpool.Pool, error) {
	pwPath := filepath.Join(dataDir+".secrets", "auth.password")
	raw, err := os.ReadFile(pwPath)
	if err != nil {
		return nil, err
	}
	pw := strings.TrimSpace(string(raw))
	if pw == "" {
		return nil, errors.New("empty auth password")
	}
	cfg, err := pgxpool.ParseConfig("postgres://boombignose_auth@127.0.0.1/boombignose?sslmode=disable")
	if err != nil {
		return nil, errors.New("invalid local authentication database configuration")
	}
	if err := bundle.ValidatePostgresPoolConfig(cfg); err != nil {
		return nil, err
	}
	cfg.ConnConfig.Host = appConn.Host
	cfg.ConnConfig.Port = appConn.Port
	cfg.ConnConfig.Password = pw
	cfg.ConnConfig.Fallbacks = nil
	if err := confinePostgresConnection(cfg.ConnConfig); err != nil {
		return nil, err
	}
	cfg.MaxConns, cfg.MinConns = 4, 0
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

func resolveFilesRoot(cfgDataDir, rtDataDir string) string {
	if strings.TrimSpace(cfgDataDir) == "" {
		if env := strings.TrimSpace(os.Getenv("OBSERP_FILES_ROOT")); env != "" && filepath.IsAbs(env) {
			return filepath.Clean(env)
		}
	}
	if dir := strings.TrimSpace(rtDataDir); dir != "" {
		return filepath.Join(dir, "attachments")
	}
	return ""
}

func loadJWTSecret(dataDir string, memoryFixture bool) ([]byte, error) {
	if !memoryFixture {
		dir := strings.TrimSpace(dataDir)
		if dir == "" {
			dir, _ = bundle.DataDir()
		}
		if dir != "" {
			if sec, err := bundle.ReadLocalJWTSecret(dir); err == nil {
				return sec, nil
			}
		}
	}
	if envSec := strings.TrimSpace(os.Getenv("SUPABASE_JWT_SECRET")); len(envSec) >= 32 {
		return []byte(envSec), nil
	}
	if envSec := strings.TrimSpace(os.Getenv("OBSERPD_JWT_SECRET")); len(envSec) >= 32 {
		return []byte(envSec), nil
	}
	return loadOrCreateSecretKey(dataDir, "obserpd_jwt.key", memoryFixture)
}

func loadOrCreateSecretKey(dataDir, filename string, ephemeral bool) ([]byte, error) {
	if !ephemeral {
		dir := strings.TrimSpace(dataDir)
		if dir == "" {
			dir, _ = bundle.DataDir()
		}
		if dir != "" {
			secrets := filepath.Clean(dir) + ".secrets"
			if mkErr := os.MkdirAll(secrets, 0o700); mkErr == nil {
				keyPath := filepath.Join(secrets, filename)
				if raw, readErr := os.ReadFile(keyPath); readErr == nil {
					trimmed := strings.TrimSpace(string(raw))
					if len(trimmed) >= 32 {
						return []byte(trimmed), nil
					}
				} else if os.IsNotExist(readErr) {
					buf := make([]byte, 32)
					if _, rErr := rand.Read(buf); rErr != nil {
						return nil, rErr
					}
					encoded := hex.EncodeToString(buf)
					if wErr := os.WriteFile(keyPath, []byte(encoded+"\n"), 0o600); wErr == nil {
						return []byte(encoded), nil
					}
				}
			}
		}
	}
	if envHex := strings.TrimSpace(os.Getenv("OBSERPD_COOKIE_KEY")); len(envHex) >= 32 && filename == "cookie_vault.key" {
		return []byte(envHex), nil
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	return key, nil
}

func parsePGBytea(v any) ([]byte, bool) {
	switch raw := v.(type) {
	case []byte:
		return raw, true
	case string:
		if trimmed, ok := strings.CutPrefix(raw, `\x`); ok {
			b, err := hex.DecodeString(trimmed)
			return b, err == nil
		}
		b, err := decodeFlexibleBytes(raw)
		return b, err == nil
	default:
		return nil, false
	}
}

func parseStringSlice(v any) []string {
	switch raw := v.(type) {
	case []string:
		return raw
	case []any:
		out := make([]string, 0, len(raw))
		for _, item := range raw {
			if s, ok := item.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func main() {
	bundle.ApplyHostInferencePolicy()
	defaultListen := strings.TrimSpace(os.Getenv("OBSERPD_LISTEN"))
	if defaultListen == "" {
		defaultListen = "127.0.0.1:0"
	}
	listenAddr := flag.String("listen", defaultListen, "listen address (loopback required unless TLS is enabled)")
	tlsCert := flag.String("tls-cert", "", "path to TLS certificate PEM for PQ-TLS 1.3")
	tlsKey := flag.String("tls-key", "", "path to TLS private key PEM for PQ-TLS 1.3")
	memoryFixture := new(bool)
	if qaFixtures {
		flag.BoolVar(memoryFixture, "memory-fixture", false, "run isolated QA fixtures")
	}
	dataDir := flag.String("data-dir", "", "native profile data directory (defaults to bundle.DataDir)")
	harnessDBPath := flag.String("harness-db", "", "encrypted SQLite path when OBSERP_SURFACE_MODE=harness")
	aiRelayAddr := flag.String("ai-tailnet-relay", strings.TrimSpace(os.Getenv("OBSERPD_AI_TAILNET_RELAY")), "run inference-only loopback llama.cpp/MLX relay for Tailscale Serve (e.g. 127.0.0.1:8080)")
	aiRelayNewToken := flag.String("ai-relay-new-token", "", "mint a tailnet AI relay device token for this device label, print it once and exit")
	tax := registerETaxFlags(flag.CommandLine)
	flag.Parse()
	if !tax.valid(*aiRelayNewToken != "" || *aiRelayAddr != "", flag.NArg()) {
		log.Fatal(errETaxProvision)
	}

	relayDataDir := func() string {
		if dir := strings.TrimSpace(*dataDir); dir != "" {
			return dir
		}
		dir, _ := bundle.DataDir()
		return dir
	}
	if label := strings.TrimSpace(*aiRelayNewToken); label != "" {
		token, err := addAIRelayDeviceToken(relayDataDir(), label)
		if err != nil {
			log.Fatalf("%v", err)
		}
		fmt.Println(token)
		return
	}
	if relayListen := strings.TrimSpace(*aiRelayAddr); relayListen != "" {
		relayCtx, relayStop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer relayStop()
		if err := runTailnetAIRelay(relayCtx, relayListen, relayDataDir()); err != nil {
			log.Fatalf("%v", err)
		}
		return
	}

	if err := policy.CheckEnv(os.Getenv); err != nil {
		log.Fatalf("policy check failed: %v", err)
	}
	if err := bundle.LoadRuntimeConfig(); err != nil && !*memoryFixture {
		log.Fatalf("runtime config failed: %v", err)
	}
	if tax.initialize {
		env := readProcessEnv()
		mode, err := bundle.CheckSurfaceMode()
		cfg := daemonConfig{Env: &env, MemoryFixture: *memoryFixture, HarnessDBPath: *harnessDBPath}
		if err != nil || !etaxAvailable() || !allowedETaxServer(cfg, mode) {
			log.Fatal(errETaxProvision)
		}
		id, err := initializeETax(tax.path)
		if err != nil {
			log.Fatal(errETaxProvision)
		}
		fmt.Println(id)
		return
	}

	httpsEnabled, certs, err := validateListenSecurity(*listenAddr, *tlsCert, *tlsKey, nil)
	if err != nil {
		log.Fatalf("%v", err)
	}

	ln, err := openDaemonListener(*listenAddr, httpsEnabled)
	if err != nil {
		log.Fatalf("listen failed: %v", err)
	}
	defer ln.Close()
	actualAddr := ln.Addr().String()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	fixturePass := strings.TrimSpace(os.Getenv("OBSERPD_FIXTURE_PASSWORD"))
	fixtureBootstrapToken := ""
	if *memoryFixture {
		if fixturePass == "" {
			fixturePass = "obserp-fixture-pass"
		}
		fixtureBootstrapToken = strings.TrimSpace(os.Getenv("OBSERPD_FIXTURE_BOOTSTRAP_TOKEN"))
	}

	rt, err := buildDaemon(ctx, daemonConfig{
		ListenAddr:            actualAddr,
		TLSCertPath:           *tlsCert,
		TLSKeyPath:            *tlsKey,
		TLSCerts:              certs,
		MemoryFixture:         *memoryFixture,
		FixturePass:           fixturePass,
		FixtureTOTPRequired:   *memoryFixture && os.Getenv("OBSERPD_FIXTURE_TOTP_REQUIRED") == "1",
		FixtureBootstrapToken: fixtureBootstrapToken,
		etaxConfig:            tax.path,
		DataDir:               *dataDir,
		HarnessDBPath:         *harnessDBPath,
	}, actualAddr)
	if err != nil {
		_ = ln.Close()
		if tax.path != "" {
			log.Fatal(errETaxProvision)
		}
		log.Fatalf("obserpd initialization failed: %v", err)
	}
	defer rt.Close()

	httpSrv := &http.Server{
		Handler:           rt.server,
		BaseContext:       func(net.Listener) context.Context { return datafactory.ViewAs(ctx, false) }, // shared until a handler proves the owner
		ReadHeaderTimeout: 5 * time.Second,
	}

	scheme := "http"
	serveLn := ln
	if httpsEnabled {
		tlsCfg, err := kernel.PQServerTLSConfig(certs)
		if err != nil {
			rt.Close()
			_ = ln.Close()
			log.Fatalf("PQServerTLSConfig failed: %v", err)
		}
		httpSrv.TLSConfig = tlsCfg
		serveLn = tls.NewListener(ln, tlsCfg)
		scheme = "https"
	}

	if err := serveDaemonHTTP(ctx, httpSrv, serveLn, scheme+"://"+actualAddr); err != nil {
		rt.Close()
		_ = ln.Close()
		log.Fatalf("serve failed: %v", err)
	}
}

func sharedUntilOwner(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r.WithContext(datafactory.ViewAs(r.Context(), false)))
	})
}
