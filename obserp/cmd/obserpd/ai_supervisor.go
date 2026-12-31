package main

import (
	"cmp"
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
)

func (rt *daemonRuntime) plannedLocalChat(ctx context.Context, actor erpwire.Actor) (datafactory.LocalRoleBackend, bool) {
	if rt.aiLifetime == nil || !bundle.DirectMLXChatFor(rt.env.AIProvider) || bundle.CheckLocalModels() != nil {
		return datafactory.LocalRoleBackend{}, false
	}
	plan, _ := rt.localRolePlan(ctx, true)
	m, ok := datafactory.DirectChatChoice(plan, "", false)
	return m, ok && rt.canUseModel(ctx, actor, m.Model)
}

// modelHeldError means another obserpd on this Mac has a chat model server loaded.
type modelHeldError struct{ holder string }

func (e *modelHeldError) Error() string {
	return "Another obserp on this Mac already has the on-device AI model loaded (" + e.holder + "). It unloads after a few idle minutes; quit it or try again then."
}

// acquireMachineChat is replaced in tests so parallel test daemons do not share the Mac's lock.
var acquireMachineChat = func() (io.Closer, error) { return lockMachineChat(mlxChatLockPath) }

// lowMemoryMessageTH is all the user sees when a model load is refused for memory; the sizes go to the log.
const lowMemoryMessageTH = "หน่วยความจำไม่พอสำหรับผู้ช่วย AI ตอนนี้ กรุณาปิดโปรแกรม AI อื่นก่อนแล้วลองใหม่"

// modelLoadRefused maps a refused load to an API error code and a message for the user.
func modelLoadRefused(err error) (code, message string, ok bool) {
	var low *datafactory.LowMemoryError
	var held *modelHeldError
	var busy *aiBusyError
	switch {
	case errors.As(err, &busy):
		return "ai_busy", aiBusyMessageTH, true
	case errors.As(err, &low):
		log.Printf("local MLX chat refused: %v", low)
		return "insufficient_memory", lowMemoryMessageTH, true
	case errors.As(err, &held):
		return "model_loaded_elsewhere", held.Error(), true
	}
	return "", "", false
}

// Only an inference handler calls this. The server outlives the request that started it.
// The error is set only when starting the server failed, or is ai_busy.
func (rt *daemonRuntime) demandLocalChat(ctx context.Context, actor erpwire.Actor, requested string) error {
	return rt.demandLocal(ctx, actor, requested, false)
}

// demandLocalImage is demandLocalChat for a turn that sends an image: it has the server alone even
// on the default model, because a vision prefill stalls the text turns decoding beside it.
func (rt *daemonRuntime) demandLocalImage(ctx context.Context, actor erpwire.Actor, requested string) error {
	return rt.demandLocal(ctx, actor, requested, true)
}

func (rt *daemonRuntime) demandLocal(ctx context.Context, actor erpwire.Actor, requested string, image bool) error {
	if rt.mobileMode || rt.aiLifetime == nil || !bundle.DirectMLXChatFor(rt.env.AIProvider) || bundle.CheckLocalModels() != nil || ctx.Err() != nil {
		return nil
	}
	plan, _ := rt.localRolePlan(ctx, true)
	m, ok := datafactory.DirectChatChoice(plan, requested, false)
	if !ok || !rt.canUseModel(ctx, actor, m.Model) {
		return nil
	}
	class := aiSeatText
	provider := "mlx"
	if !image && rt.env.AIProvider == "omlx" {
		class, provider = "omlx", "omlx"
	}
	if def, ok := datafactory.DirectChatChoice(plan, "", false); image || !ok || !strings.EqualFold(def.Model, m.Model) {
		class = aiSeatImage // another model than the resident chat swaps the weights, so it has the server alone
	}
	// The seat lasts until ctx ends, like the hold; a request that gives up in line starts nothing.
	asked := time.Now()
	if _, err := rt.aiSeats.acquire(ctx, actor.UserID(), class, m.Model, nil); err != nil {
		if _, _, busy := modelLoadRefused(err); busy {
			return err
		}
		return nil
	}
	seated := time.Now()
	rt.holdLocalChat(ctx)
	choices := []datafactory.LocalRoleBackend{m}
	// Only default text calls can follow the resident fallback. OCR and explicit
	// callers use the exact model name they asked for in the inference request.
	if !image && requested == "" {
		for _, alt := range plan {
			if alt.Role == "chat" && alt.Backend == "mlx" && alt.Path != "" && alt.Model != "" &&
				!strings.EqualFold(alt.Model, m.Model) && !datafactory.IsDerivedModelName(alt.Model) &&
				!strings.Contains(strings.ToLower(alt.Model), "cloud") && rt.canUseModel(ctx, actor, alt.Model) {
				choices = append(choices, alt)
			}
		}
	}
	err := rt.ensureChatProvider(ctx, provider, choices, func(ctx context.Context, selected datafactory.LocalRoleBackend, port string) (*exec.Cmd, error) {
		// Never expose another checkpoint as an alias on a fallback server:
		// asking Python for it would load a second set of weights outside the guard.
		if selected.Model != m.Model {
			return rt.dataFactory.MLXChatServerCommand(ctx, selected, port, nil)
		}
		return rt.dataFactory.MLXChatServerCommand(ctx, selected, port, plan)
	})
	if active := rt.aiSeats.resident.Load(); err == nil && active != nil && active.isAlive() && active.ModelID != m.Model {
		if !rt.isChatFallback(active, choices) {
			return &aiBusyError{}
		}
		m.Model = active.ModelID
	}
	// The image time split (D5): the seat wait and the model load or swap; the vision read follows.
	if wait, load := seated.Sub(asked), time.Since(seated); class == aiSeatImage || wait+load > time.Second {
		log.Printf("local MLX chat: %s turn on %s waited %s for a seat, %s for the model", class, m.Model, wait.Round(time.Millisecond), load.Round(time.Millisecond))
	}
	return err
}

// handleAIChatWarm starts the chat model when the chat opens, so the first answer does not wait
// for the load. The server keeps loading the weights after this returns.
func (rt *daemonRuntime) handleAIChatWarm(nowFn func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodPost) {
			return
		}
		ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, nowFn(), "")
		if !ok {
			return
		}
		// Reopening the drawer immediately after a reply needs no new prefill.
		resident := rt.aiSeats.resident.Load()
		if rt.aiInUse.Load() > 0 || (resident != nil && resident.isAlive() && time.Since(time.Unix(0, rt.aiLastUse.Load())) < aiHealthyFor) {
			rpcutil.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
			return
		}
		if code, msg, refused := modelLoadRefused(rt.demandLocalChat(ctx, actor, "")); refused {
			rpcutil.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{"error": code, "message": msg})
			return
		}
		rt.warmLocalChat(ctx, actor)
		rpcutil.WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}

// warmLocalChat reads the running chat server's weights back in. A busy Mac swaps the resident
// 35B out, and an MoE model pages in only the experts its tokens route to, so after a short warm
// the first answers took 55-90 s (AU4 run 1). ~600 varied tokens reach nearly all 256 experts of
// every layer. The prompt opens with the time so the server's prompt cache cannot answer it from
// an earlier warm. The client ignores the reply, so the wait costs no one.
func (rt *daemonRuntime) warmLocalChat(ctx context.Context, actor erpwire.Actor) {
	m := rt.activeManagedRuntime()
	if m == nil || !m.automatic || !rt.canUseModel(ctx, actor, m.ModelID) {
		return
	}
	backend := localAIBackend{Provider: m.Provider, Protocol: "openai", Origin: m.Origin}
	prompt := warmPrompt
	if m.ModelID == datafactory.DefaultMLXChat {
		// Dense layers touch every weight on the first token. A long MoE
		// prefill would keep the user's first message waiting for their seat.
		prompt = "Reply OK."
	}
	if _, err := rt.callLocalAITextWithTemp(ctx, backend, m.ModelID, time.Now().Format(time.RFC3339Nano), prompt, 1, 0); err != nil {
		log.Printf("local MLX chat: warm prefill: %v", err)
	}
}

// warmPrompt mixes the Thai, English, numbers and JSON that hospital ERP turns carry.
const warmPrompt = `อ่านบันทึกต่อไปนี้ แล้วตอบเพียงคำว่า OK
แผนกผู้ป่วยนอกรับผู้ป่วยใหม่ 128 ราย วันจันทร์ที่ 7 ธันวาคม 2569 แพทย์ตรวจโรคความดันโลหิตสูง เบาหวาน และไข้หวัดใหญ่ ` +
	`พยาบาลคัดกรองวัดสัญญาณชีพ ชีพจร 88 ครั้งต่อนาที อุณหภูมิ 37.8 องศาเซลเซียส ห้องยาจ่ายพาราเซตามอล 500 มิลลิกรัม อะม็อกซีซิลลิน ` +
	`และเมทฟอร์มิน คลังเวชภัณฑ์แจ้งว่าถุงมือยางและหน้ากากอนามัยใกล้หมด ฝ่ายจัดซื้อออกใบสั่งซื้อเลขที่ PO-2569-0412 ถึงบริษัทผู้จำหน่าย ` +
	`การเงินบันทึกใบแจ้งหนี้ ภาษีมูลค่าเพิ่มร้อยละ 7 สิทธิบัตรทอง ประกันสังคม และข้าราชการเบิกจ่ายตรง ห้องปฏิบัติการรายงานผลน้ำตาลในเลือด ` +
	`ค่าฮีโมโกลบินเอวันซี และการเพาะเชื้อ ฝ่ายบุคคลจัดเวรพยาบาลกะดึก ลาพักร้อน และอบรมการช่วยชีวิตขั้นสูง ห้องฉุกเฉินรับอุบัติเหตุจราจร ` +
	`ส่งต่อผู้ป่วยไปโรงพยาบาลศูนย์ด้วยรถพยาบาล งานเวชระเบียนสแกนเอกสาร ใบรับรองแพทย์ และใบยินยอมรักษา ` +
	`ระบบคลังความรู้ค้นหาบทความเรื่องการล้างมือ การแยกขยะติดเชื้อ และขั้นตอนการเบิกยาเสพติดให้โทษ
The outpatient clinic admitted 42 follow-up visits; triage flagged sepsis risk, chest pain and a suspected stroke. ` +
	`Pharmacy reconciled stock: ceftriaxone 1 g vials, insulin glargine pens, salbutamol inhalers. Finance posted invoice INV-0098 ` +
	`for 15,750.25 THB, net 30 days, cost centre ICU-02. HR approved overtime, payroll closes on the 25th. ` +
	`Lab: HbA1c 7.9%, eGFR 54 mL/min/1.73m2, CRP 18 mg/L, WBC 11.2 x10^9/L.
{"tool":"search_records","arguments":{"model":"stock.move","filters":[["state","=","done"],["date",">=","2026-12-01"]],"limit":20}}
{"tool":"create_task","arguments":{"title":"Restock N95 masks","due":"2026-12-15","assignee":"procurement","priority":2}}
SELECT ward, count(*) AS beds_free FROM bed WHERE occupied = false GROUP BY ward ORDER BY beds_free DESC;`

// ensurePlannedChat starts the plan's chat server for the request ctx. A request cancelled while it
// waited for another start starts nothing; a server it starts lives on with the daemon (aiLifetime).
func (rt *daemonRuntime) ensurePlannedChat(req context.Context, plan []datafactory.LocalRoleBackend, command func(context.Context, datafactory.LocalRoleBackend, string) (*exec.Cmd, error)) error {
	return rt.ensureChatProvider(req, "mlx", plan, command)
}

func (rt *daemonRuntime) ensureChatProvider(req context.Context, provider string, plan []datafactory.LocalRoleBackend, command func(context.Context, datafactory.LocalRoleBackend, string) (*exec.Cmd, error)) error {
	// A turn on the resident model that answered /health a moment ago skips the start lock, so concurrent
	// seated turns do not queue behind each other's 350 ms probe (D5 part 3).
	// shortcut: a server that hangs within aiHealthyFor of its last good probe is trusted until the
	// mark ages; probe on a timer if such hangs show up.
	// It reads the published resident server, not aiMu, which a model start holds.
	ready := func() bool {
		m := rt.aiSeats.resident.Load()
		return m != nil && m.automatic && m.Provider == provider && m.isAlive() && m.healthyAt.Load() > time.Now().Add(-aiHealthyFor).UnixNano() &&
			(plannedChatModel(plan) == m.ModelID || rt.isChatFallback(m, plan))
	}
	if ready() {
		return nil
	}
	rt.aiStartMu.Lock()
	defer rt.aiStartMu.Unlock()
	// A previous holder may have started or probed this model while we waited.
	if req.Err() != nil || rt.aiAutoDisabled || ready() {
		return nil
	}
	ctx := req
	if rt.aiLifetime != nil {
		ctx = rt.aiLifetime
	}
	if m := rt.activeManagedRuntime(); m != nil {
		if !m.automatic {
			return nil
		}
		if m.Provider != provider {
			// A nested image read must not evict another user's text stream.
			if provider == "mlx" && rt.aiSeats.othersOn(req, m.ModelID) > 0 {
				return &aiBusyError{}
			}
		} else if probeLoopbackEndpointOK(ctx, m.Origin+"/health") {
			m.missedHealthChecks = 0
			m.healthyAt.Store(time.Now().UnixNano())
			rt.aiSeats.resident.Store(m)
			if rt.isChatFallback(m, plan) || !rt.swapsResidentChat(req, m, plan) {
				return nil
			}
		} else if m.missedHealthChecks++; m.missedHealthChecks < 3 || req.Err() != nil || rt.otherChatHolders(req) > 0 {
			// A server busy with another request's stream answers /health late: stop only an unused one.
			return nil
		}
		rt.stopManagedAIRuntime()
	}
	for _, model := range plan {
		if model.Role != "chat" || model.Backend != "mlx" {
			continue
		}
		if _, _, serving := rt.mlxServerFor(ctx, model); serving {
			return nil
		}
		// A crashed server restarted before the supervisor's next pass still holds the lock.
		rt.aiMu.Lock()
		if rt.aiChatLock == nil {
			lock, err := acquireMachineChat()
			if err != nil {
				rt.aiMu.Unlock()
				log.Printf("local MLX chat refused: %v", err)
				return err
			}
			rt.aiChatLock = lock
		}
		rt.aiMu.Unlock()
		err := rt.startPlannedChat(ctx, provider, model, command)
		var low *datafactory.LowMemoryError
		if errors.As(err, &low) && req.Err() == nil {
			// Keep both the start mutex and the machine lock through every attempt.
			// MLXChatServerCommand rechecks trust and live memory for each checkpoint.
			for _, alt := range chatAlternatives(plan, model.Model) {
				if req.Err() != nil || ctx.Err() != nil {
					break
				}
				err = rt.startPlannedChat(ctx, provider, alt, command)
				if err == nil {
					rt.rolePlans.fallback.Store(rt.aiSeats.resident.Load())
					log.Printf("local MLX chat: memory fallback from %s (need %.1f GiB, free %.1f GiB) to %s", model.Model, low.NeedGB, low.AvailableGB, alt.Model)
					break
				}
				var refused *datafactory.LowMemoryError
				if !errors.As(err, &refused) {
					break
				}
			}
		}
		if err != nil {
			rt.releaseMachineChat()
		}
		return err
	}
	return nil
}

// Largest verified checkpoint first. Ties keep the installed plan's priority.
// Reading shard sizes is only necessary after a real memory refusal.
func chatAlternatives(plan []datafactory.LocalRoleBackend, preferred string) []datafactory.LocalRoleBackend {
	sizes := make(map[string]int64)
	var alternatives []datafactory.LocalRoleBackend
	for _, alt := range plan {
		if alt.Role == "chat" && alt.Backend == "mlx" && alt.Model != preferred {
			sizes[alt.Path] = datafactory.MLXWeightBytes(alt.Path)
			alternatives = append(alternatives, alt)
		}
	}
	slices.SortStableFunc(alternatives, func(a, b datafactory.LocalRoleBackend) int {
		return cmp.Compare(sizes[b.Path], sizes[a.Path])
	})
	return alternatives
}

// swapsResidentChat reports a request for another model than the healthy resident server's. The
// daemon then stops the server before starting the requested model, so the start's memory check
// counts what the old model frees. Naming the model to the running server instead makes mlx_lm load
// it while its generate loop still holds the old one: the 35B and the 27B (44 GiB of 48) were both
// resident outside the check, and the image request timed out at 180 s (D6, item 268).
// The seat queue lets the swap wait: an image turn is seated only when no text turn is, so the
// swap cuts off no reply. A request still seated on the resident model (an image turn's own
// answer) keeps it; a hold without a seat (kb retrieval before its answer) does not.
func (rt *daemonRuntime) swapsResidentChat(req context.Context, m *managedAIRuntime, plan []datafactory.LocalRoleBackend) bool {
	want := plannedChatModel(plan)
	// Default seats name the preferred model even while the fallback serves
	// them. Do not let an exact request swap it out under another text turn.
	if m == rt.rolePlans.fallback.Load() && rt.aiSeats.othersOn(req, want) > 0 {
		return false
	}
	swap := want != "" && want != m.ModelID && rt.aiSeats.othersOn(req, m.ModelID) == 0
	if swap {
		log.Printf("local MLX chat: replacing %s with %s", m.ModelID, want)
	}
	return swap
}

// aiHealthyFor is how long a good /health answer lets turns on the same model skip the probe.
const aiHealthyFor = 10 * time.Second

func plannedChatModel(plan []datafactory.LocalRoleBackend) string {
	for _, model := range plan {
		if model.Role == "chat" && model.Backend == "mlx" {
			return model.Model
		}
	}
	return ""
}

func (rt *daemonRuntime) startPlannedChat(ctx context.Context, provider string, model datafactory.LocalRoleBackend, command func(context.Context, datafactory.LocalRoleBackend, string) (*exec.Cmd, error)) error {
	addr, err := reserveLoopbackPort(0)
	if err != nil {
		return err
	}
	_, port, _ := net.SplitHostPort(addr)
	origin := "http://" + addr
	started := &managedAIRuntime{Provider: provider, ModelID: model.Model, Origin: origin, automatic: true}
	if provider == "omlx" {
		if err := rt.startOMLX(ctx, started, model, port); err != nil {
			return err
		}
	} else {
		cmd, err := command(ctx, model, port)
		if err != nil {
			log.Printf("local MLX chat unavailable: %v", err)
			return err
		}
		done, _, code, detail := startManagedProcess(ctx, cmd, origin+"/health")
		if code != "" {
			if ctx.Err() == nil {
				log.Printf("local MLX chat startup: %s %s", code, detail)
			}
			return errors.New("local MLX chat startup: " + code)
		}
		started.cmd, started.done = cmd, done
	}
	rt.aiMu.Lock()
	started.healthyAt.Store(time.Now().UnixNano()) // startManagedProcess waited for /health
	rt.aiManaged = started
	rt.aiMu.Unlock()
	rt.aiSeats.resident.Store(started)
	rt.aiLastUse.Store(time.Now().UnixNano()) // a fresh load counts as use, so pressure does not unload it at once
	return nil
}

func (rt *daemonRuntime) releaseMachineChat() {
	rt.aiMu.Lock()
	lock := rt.aiChatLock
	rt.aiChatLock = nil
	rt.aiMu.Unlock()
	if lock != nil {
		_ = lock.Close()
	}
}

// holdLocalChat keeps the server loaded until ctx (the request or task using it) ends. The idle
// clock starts when the last holder is done. A request holds once however often it asks (by its
// Done channel, which WithValue keeps), so a swap can tell another request's use from its own.
func (rt *daemonRuntime) holdLocalChat(ctx context.Context) {
	done := ctx.Done()
	rt.aiMu.Lock()
	_, held := rt.aiHolders[done]
	if !held && done != nil {
		if rt.aiHolders == nil {
			rt.aiHolders = map[<-chan struct{}]struct{}{}
		}
		rt.aiHolders[done] = struct{}{}
	}
	if !held {
		rt.aiInUse.Add(1) // under aiMu with the holder set, so otherChatHolders reads both at one moment
	}
	rt.aiMu.Unlock()
	if held {
		return
	}
	context.AfterFunc(ctx, func() {
		rt.aiLastUse.Store(time.Now().UnixNano())
		rt.aiMu.Lock()
		delete(rt.aiHolders, done)
		rt.aiInUse.Add(-1)
		rt.aiMu.Unlock()
	})
}

// otherChatHolders counts holds other than req's own. A request whose hold ended mid-check (it was
// cancelled) is no longer counted, so the remaining holds all belong to other requests.
func (rt *daemonRuntime) otherChatHolders(req context.Context) int32 {
	rt.aiMu.Lock()
	defer rt.aiMu.Unlock()
	n := rt.aiInUse.Load()
	if _, self := rt.aiHolders[req.Done()]; self {
		n--
	}
	return n
}

// aiIdleSetting reads a Go duration such as 5m; 0 keeps the model loaded.
func aiIdleSetting(name string, def time.Duration) time.Duration {
	if d, err := time.ParseDuration(strings.TrimSpace(os.Getenv(name))); err == nil && d >= 0 {
		return d
	}
	return def
}

// unloadIdleModels frees the Mac-wide chat lock when no chat server runs. It stops the chat
// server (which also serves OCR and image chat) and the embedder once idle for their timeouts
// (0 keeps them). Memory pressure shortens both to pressureIdle but no further, so a model
// just loaded or used stays. Models in use stay.
func (rt *daemonRuntime) unloadIdleModels(now time.Time, chatIdle, embedIdle time.Duration, level int) {
	rt.aiStartMu.Lock()
	chatIdle = rt.idleUnderPressure(chatIdle, level)
	if m := rt.activeManagedRuntime(); m == nil {
		// No server runs (it crashed or was killed from outside). Starts hold aiStartMu, so no
		// restart is underway: free the Mac-wide lock for the other daemons.
		rt.releaseMachineChat()
	} else if m.automatic && rt.aiInUse.Load() == 0 && chatIdle > 0 && now.Sub(time.Unix(0, rt.aiLastUse.Load())) >= chatIdle {
		rt.stopManagedAIRuntime() // no log write between the hold check and the stop
		log.Printf("local MLX chat: unloaded %s (idle %s, memory pressure level %d)", m.ModelID, chatIdle, level)
	}
	rt.aiStartMu.Unlock()
	idle := func() time.Duration { return rt.idleUnderPressure(embedIdle, level) }
	if rt.dataFactory != nil && rt.dataFactory.ReleaseIdleEmbedder(now, idle, false) {
		log.Printf("local MLX embedder: unloaded idle workers (memory pressure level %d)", level)
	}
}

// idleUnderPressure shortens idle to pressureIdle. It reads the holds, so call it right before the
// release it guards, never before a wait: a turn that starts during the wait would lose its workers.
func (rt *daemonRuntime) idleUnderPressure(idle time.Duration, level int) time.Duration {
	if rt.aiInUse.Load() > 0 {
		return 0 // a turn's hold keeps every model through gaps between its tool calls, until it ends (AU4 fix b)
	}
	if cool := pressureIdle(level, rt.aiInUse.Load() > 0); cool > 0 && (idle == 0 || idle > cool) {
		return cool
	}
	return idle
}

// releaseIdleChat stops the chat server when no request holds it, so another model's refused load
// fits. A chat start holds aiStartMu and is then the load asking, so this stops nothing.
func (rt *daemonRuntime) releaseIdleChat() bool {
	if !rt.aiStartMu.TryLock() {
		return false
	}
	defer rt.aiStartMu.Unlock()
	m := rt.activeManagedRuntime()
	if m == nil || !m.automatic || rt.aiInUse.Load() != 0 {
		return false
	}
	rt.stopManagedAIRuntime()
	log.Printf("local MLX chat: unloaded %s (idle, another model needs the memory)", m.ModelID)
	return true
}

// pressureIdle is how long a model must sit idle before memory pressure unloads it (0: no pressure).
// Unloading at once on a rise to warning stopped the chat 4 s into a kb/ask, whose own retrieval had
// raised the level, and the ask then had to reload it (D5). D5 steps came 5-94 s apart; 2 min spans
// reading an answer and stays under the 10 min idle timeout. Critical means swap is near: 30 s.
// A turn in flight gets no shortening: its own 35B page-in raises the level, and its next tool
// call needs the embed, rerank and OCR workers the shortening would stop (AU4 run 1).
func (rt *daemonRuntime) currentMemoryPressure() int {
	if rt != nil && rt.memoryPressureFn != nil {
		return rt.memoryPressureFn()
	}
	return memoryPressureLevel()
}

func pressureIdle(level int, turnInFlight bool) time.Duration {
	switch {
	case turnInFlight:
		return 0
	case level >= memoryPressureCritical:
		return 30 * time.Second
	case level >= memoryPressureWarn:
		return 5 * time.Minute
	}
	return 0
}

// superviseModelMemory runs for the daemon's lifetime. Speech needs nothing here: each
// transcription is a one-shot worker that exits with its request.
func (rt *daemonRuntime) superviseModelMemory(ctx context.Context, every time.Duration, pressureLevel func() int) {
	chatIdle := aiIdleSetting("OBSERP_AI_CHAT_IDLE", 10*time.Minute)
	embedIdle := aiIdleSetting("OBSERP_AI_EMBED_IDLE", 10*time.Minute)
	tick := time.NewTicker(every)
	defer tick.Stop()
	last := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		level := pressureLevel()
		if level != last {
			log.Printf("memory pressure level %d -> %d", last, level)
			last = level
		}
		rt.unloadIdleModels(time.Now(), chatIdle, embedIdle, level)
	}
}
