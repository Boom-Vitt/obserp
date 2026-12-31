package kernel

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/jackc/pgx/v5"
)

const (
	defaultWSChannel    = "obserp_ws_events"
	defaultMaxWSClients = 1024
	defaultWSSendBuffer = 64
	defaultWSPing       = 25 * time.Second
	defaultWSWriteWait  = 5 * time.Second
	maxPGNotifyBytes    = 8192
	maxWSReadBytes      = 4096
)

var (
	pgChannelPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)
	allowedWSTables  = map[string]struct{}{
		"notifications":   {},
		"chat_messages":   {},
		"inbox_messages":  {},
		"agent_approvals": {},
	}
	allowedWSOps = map[string]struct{}{
		"INSERT": {},
		"UPDATE": {},
		"DELETE": {},
	}
)

// Event represents a tenant-scoped real-time notification pushed over /ws.
// Database events carry metadata identifiers only (never message bodies or PII).
type Event struct {
	Channel   string          `json:"channel"`
	OrgID     string          `json:"org_id"`
	UserID    string          `json:"user_id,omitempty"`
	Table     string          `json:"table,omitempty"`
	Op        string          `json:"op,omitempty"`
	RecordID  string          `json:"id,omitempty"`
	Seq       uint64          `json:"seq"`
	EmittedAt time.Time       `json:"emitted_at"`
	Payload   json.RawMessage `json:"payload,omitempty"`
}

// WSAuthenticator verifies an incoming /ws HTTP request and returns the
// caller's bound tenant (orgID) and user identity (userID).
type WSAuthenticator func(r *http.Request) (orgID, userID string, err error)

// WSBusOptions configures origin verification, authentication, and backpressure bounds.
type WSBusOptions struct {
	CheckOrigin  func(r *http.Request) bool
	Authenticate WSAuthenticator
	MaxClients   int
	SendBuffer   int
	PingInterval time.Duration
	WriteTimeout time.Duration
}

type wsClient struct {
	orgID     string
	userID    string
	conn      *websocket.Conn
	send      chan []byte
	closeOnce sync.Once
}

func (c *wsClient) closeConn() {
	c.closeOnce.Do(func() {
		_ = c.conn.Close()
	})
}

// WSBus fans out real-time Postgres LISTEN/NOTIFY and AI stream events to
// authenticated WebSocket clients with strict org_id isolation.
type WSBus struct {
	checkOrigin  func(r *http.Request) bool
	authenticate WSAuthenticator
	upgrader     websocket.Upgrader
	maxClients   int
	sendBuffer   int
	pingInterval time.Duration
	writeTimeout time.Duration

	seq atomic.Uint64

	mu      sync.RWMutex
	closed  bool
	clients map[*wsClient]struct{}
	byOrg   map[string]map[*wsClient]struct{}
}

// NewWSBus constructs a tenant-isolated WebSocket notification hub.
func NewWSBus(opts WSBusOptions) *WSBus {
	maxClients := opts.MaxClients
	if maxClients <= 0 {
		maxClients = defaultMaxWSClients
	}
	sendBuf := opts.SendBuffer
	if sendBuf <= 0 {
		sendBuf = defaultWSSendBuffer
	}
	ping := opts.PingInterval
	if ping <= 0 {
		ping = defaultWSPing
	}
	writeWait := opts.WriteTimeout
	if writeWait <= 0 {
		writeWait = defaultWSWriteWait
	}
	auth := opts.Authenticate
	if auth == nil {
		auth = func(r *http.Request) (string, string, error) {
			sess, ok := SessionFromContext(r.Context())
			if !ok || sess.OrgID == "" || sess.UserID == "" {
				return "", "", erpwire.ErrUnauthenticated
			}
			return sess.OrgID, sess.UserID, nil
		}
	}
	checkOrigin := opts.CheckOrigin
	if checkOrigin == nil {
		// Fail closed unless an explicit same-origin check is wired in.
		checkOrigin = func(*http.Request) bool { return false }
	}
	return &WSBus{
		checkOrigin:  checkOrigin,
		authenticate: auth,
		upgrader: websocket.Upgrader{
			ReadBufferSize:  1024,
			WriteBufferSize: 4096,
			CheckOrigin:     checkOrigin,
		},
		maxClients:   maxClients,
		sendBuffer:   sendBuf,
		pingInterval: ping,
		writeTimeout: writeWait,
		clients:      make(map[*wsClient]struct{}),
		byOrg:        make(map[string]map[*wsClient]struct{}),
	}
}

// ServeHTTP enforces origin, Fetch Metadata, and tenant auth before upgrading to WebSocket.
func (b *WSBus) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !hasSameOriginFetchSite(r) || !b.checkOrigin(r) {
		http.Error(w, "forbidden websocket origin", http.StatusForbidden)
		return
	}
	orgID, userID, err := b.authenticate(r)
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	if strings.TrimSpace(orgID) == "" || strings.TrimSpace(userID) == "" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	b.mu.RLock()
	closed := b.closed
	count := len(b.clients)
	b.mu.RUnlock()
	if closed {
		http.Error(w, "service shutting down", http.StatusServiceUnavailable)
		return
	}
	if count >= b.maxClients {
		http.Error(w, "too many websocket clients", http.StatusServiceUnavailable)
		return
	}

	// Gorilla writes the 101 directly to the connection. Forward the vault's
	// Set-Cookie explicitly so the browser keeps the newly rotated credentials.
	responseHeader := http.Header{"Set-Cookie": w.Header().Values("Set-Cookie")}
	conn, err := b.upgrader.Upgrade(w, r, responseHeader)
	if err != nil {
		return
	}
	client := &wsClient{
		orgID:  orgID,
		userID: userID,
		conn:   conn,
		send:   make(chan []byte, b.sendBuffer),
	}
	if !b.addClient(client) {
		client.closeConn()
		return
	}

	go b.writePump(client)
	b.readPump(client)
}

func (b *WSBus) addClient(c *wsClient) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || len(b.clients) >= b.maxClients {
		return false
	}
	b.clients[c] = struct{}{}
	group := b.byOrg[c.orgID]
	if group == nil {
		group = make(map[*wsClient]struct{})
		b.byOrg[c.orgID] = group
	}
	group[c] = struct{}{}
	return true
}

func (b *WSBus) removeClient(c *wsClient) {
	b.mu.Lock()
	_, present := b.clients[c]
	if present {
		delete(b.clients, c)
		if group := b.byOrg[c.orgID]; group != nil {
			delete(group, c)
			if len(group) == 0 {
				delete(b.byOrg, c.orgID)
			}
		}
		close(c.send)
	}
	b.mu.Unlock()
	c.closeConn()
}

func (b *WSBus) readPump(c *wsClient) {
	defer b.removeClient(c)
	c.conn.SetReadLimit(maxWSReadBytes)
	pongWait := max(b.pingInterval*2, 10*time.Second)
	_ = c.conn.SetReadDeadline(time.Now().Add(pongWait))
	c.conn.SetPongHandler(func(string) error {
		return c.conn.SetReadDeadline(time.Now().Add(pongWait))
	})
	for {
		if _, _, err := c.conn.ReadMessage(); err != nil {
			return
		}
	}
}

func (b *WSBus) writePump(c *wsClient) {
	ticker := time.NewTicker(b.pingInterval)
	defer func() {
		ticker.Stop()
		b.removeClient(c)
	}()
	for {
		select {
		case msg, ok := <-c.send:
			_ = c.conn.SetWriteDeadline(time.Now().Add(b.writeTimeout))
			if !ok {
				_ = c.conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}
			if err := c.conn.WriteMessage(websocket.TextMessage, msg); err != nil {
				return
			}
		case <-ticker.C:
			_ = c.conn.SetWriteDeadline(time.Now().Add(b.writeTimeout))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

// Publish pushes evt exclusively to connected clients belonging to evt.OrgID
// (and matching evt.UserID when non-empty). Returns the number of enqueued deliveries.
func (b *WSBus) Publish(evt Event) int {
	if b == nil || strings.TrimSpace(evt.OrgID) == "" {
		return 0
	}
	if evt.Seq == 0 {
		evt.Seq = b.seq.Add(1)
	}
	if evt.EmittedAt.IsZero() {
		evt.EmittedAt = time.Now().UTC()
	}
	raw, err := json.Marshal(evt)
	if err != nil {
		return 0
	}

	b.mu.RLock()
	if b.closed {
		b.mu.RUnlock()
		return 0
	}
	group := b.byOrg[evt.OrgID]
	if len(group) == 0 {
		b.mu.RUnlock()
		return 0
	}
	delivered := 0
	var slow []*wsClient
	for c := range group {
		if evt.UserID != "" && c.userID != evt.UserID {
			continue
		}
		select {
		case c.send <- raw:
			delivered++
		default:
			slow = append(slow, c)
		}
	}
	b.mu.RUnlock()

	for _, c := range slow {
		b.removeClient(c)
	}
	return delivered
}

// PublishAIStream pushes a typed AI token/status chunk to a single user within orgID.
func (b *WSBus) PublishAIStream(orgID, userID string, payload json.RawMessage) int {
	if strings.TrimSpace(userID) == "" {
		return 0
	}
	return b.Publish(Event{
		Channel: "ai.stream",
		OrgID:   orgID,
		UserID:  userID,
		Payload: payload,
	})
}

type pgNotifyEnvelope struct {
	OrgID  string `json:"org_id"`
	UserID string `json:"user_id,omitempty"`
	Table  string `json:"table"`
	Op     string `json:"op"`
	ID     string `json:"id,omitempty"`
}

// HandlePGNotification validates metadata-only JSON from PostgreSQL LISTEN/NOTIFY
// and fans it out to matching WebSocket subscribers.
func (b *WSBus) HandlePGNotification(raw string) (int, error) {
	if len(raw) == 0 || len(raw) > maxPGNotifyBytes {
		return 0, errors.New("kernel: invalid pg_notify payload size")
	}
	var msg pgNotifyEnvelope
	if json.Unmarshal([]byte(raw), &msg) != nil {
		return 0, errors.New("kernel: malformed pg_notify JSON")
	}
	if uuid.Validate(msg.OrgID) != nil {
		return 0, errors.New("kernel: pg_notify requires valid org_id")
	}
	if msg.UserID != "" && uuid.Validate(msg.UserID) != nil {
		return 0, errors.New("kernel: pg_notify user_id must be empty or UUID")
	}
	if msg.ID != "" && uuid.Validate(msg.ID) != nil {
		return 0, errors.New("kernel: pg_notify record id must be empty or UUID")
	}
	if _, ok := allowedWSTables[msg.Table]; !ok {
		return 0, errors.New("kernel: pg_notify table is not allowlisted")
	}
	op := strings.ToUpper(strings.TrimSpace(msg.Op))
	if _, ok := allowedWSOps[op]; !ok {
		return 0, errors.New("kernel: pg_notify op is not allowlisted")
	}
	delivered := b.Publish(Event{
		Channel:  "db." + msg.Table,
		OrgID:    msg.OrgID,
		UserID:   msg.UserID,
		Table:    msg.Table,
		Op:       op,
		RecordID: msg.ID,
	})
	return delivered, nil
}

// ListenPostgres connects with cfg (for instance a 0700 AF_UNIX Postgres socket)
// and continuously bridges LISTEN/NOTIFY frames onto WSBus with zero SQL polling.
func (b *WSBus) ListenPostgres(ctx context.Context, cfg *pgx.ConnConfig, channel string) error {
	channel, err := postgresListenChannel(channel)
	if err != nil {
		return err
	}
	return b.listenPostgres(ctx, cfg, channel, nil)
}

// StartPostgresListener registers LISTEN before returning, then reconnects on
// the same connection config until ctx is canceled.
func (b *WSBus) StartPostgresListener(ctx context.Context, cfg *pgx.ConnConfig, channel string) error {
	channel, err := postgresListenChannel(channel)
	if err != nil {
		return err
	}
	conn, err := connectPostgresListener(ctx, cfg, channel)
	if err != nil {
		return errors.New("kernel: PostgreSQL LISTEN initialization failed")
	}
	go func() { _ = b.listenPostgres(ctx, cfg, channel, conn) }()
	return nil
}

func postgresListenChannel(channel string) (string, error) {
	if channel == "" {
		channel = defaultWSChannel
	}
	if !pgChannelPattern.MatchString(channel) {
		return "", errors.New("kernel: invalid PostgreSQL LISTEN channel identifier")
	}
	return channel, nil
}

func (b *WSBus) listenPostgres(ctx context.Context, cfg *pgx.ConnConfig, channel string, conn *pgx.Conn) error {
	const minBackoff = 100 * time.Millisecond
	backoff := minBackoff
	for ctx.Err() == nil || conn != nil {
		if conn == nil {
			conn, _ = connectPostgresListener(ctx, cfg, channel)
		}
		if conn != nil {
			b.readPostgresNotifications(ctx, conn)
			conn = nil
			backoff = minBackoff
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
		backoff = min(2*backoff, 2*time.Second)
	}
	return ctx.Err()
}

func connectPostgresListener(ctx context.Context, cfg *pgx.ConnConfig, channel string) (*pgx.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	conn, err := pgx.ConnectConfig(ctx, cfg.Copy())
	if err != nil {
		return nil, err
	}
	if _, err := conn.Exec(ctx, "LISTEN "+channel); err != nil {
		closePostgresListener(conn)
		return nil, err
	}
	return conn, nil
}

func (b *WSBus) readPostgresNotifications(ctx context.Context, conn *pgx.Conn) {
	defer closePostgresListener(conn)
	for {
		notif, err := conn.WaitForNotification(ctx)
		if err != nil {
			return
		}
		_, _ = b.HandlePGNotification(notif.Payload)
	}
}

func closePostgresListener(conn *pgx.Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = conn.Close(ctx)
}

// ClientCount reports the number of connected WebSocket clients.
func (b *WSBus) ClientCount() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.clients)
}

// Close terminates all active WebSocket connections cleanly.
func (b *WSBus) Close() {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	list := make([]*wsClient, 0, len(b.clients))
	for c := range b.clients {
		delete(b.clients, c)
		close(c.send)
		list = append(list, c)
	}
	clear(b.byOrg)
	b.mu.Unlock()

	for _, c := range list {
		c.closeConn()
	}
}

func hasSameOriginFetchSite(r *http.Request) bool {
	values := r.Header.Values("Sec-Fetch-Site")
	for _, v := range values {
		if strings.TrimSpace(v) != "same-origin" {
			return false
		}
	}
	return true
}
