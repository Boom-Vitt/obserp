package datafactory

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

func isDomainRelation(rel string) bool {
	switch rel {
	case "CONTAINS", "BELONGS_TO", "USES_AGENT", "SIMILAR_TO", "CHECKPOINT_OF", "REFERENCES", "เกี่ยวข้องกับ":
		return false
	}
	return rel != ""
}

var asciiFolderKeyRe = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)

func isFolderOrInternalChip(id, label string) bool {
	trim := strings.TrimSpace(label)
	if trim == "" || id == "community:ocr" || strings.HasPrefix(id, "folder:") {
		return true
	}
	if strings.HasPrefix(id, "community:") && !strings.HasPrefix(id, "community:cat:") {
		return true
	}
	if asciiFolderKeyRe.MatchString(trim) && !thaiRunePattern.MatchString(trim) {
		return true
	}
	return false
}

type thaiDocMeta struct {
	DocCode           string
	Title             string
	Category          string
	Department        string
	Tags              []string
	Body              string
	IsStructuredKBDoc bool
}

type thaiPolicyRef struct {
	Code   string
	Title  string
	NodeID string
}

func registerThaiPolicy(refs map[string]thaiPolicyRef, ref thaiPolicyRef) {
	// A repeated code in different folders cannot identify a unique destination.
	if previous, ok := refs[ref.Code]; ok && previous.NodeID != ref.NodeID {
		refs[ref.Code] = thaiPolicyRef{}
		return
	}
	refs[ref.Code] = ref
}

type thaiSessionDoc struct {
	Code  string
	Title string
	Body  string
}

type thaiSessionMeta struct {
	Label     string
	Summary   string
	CitedDocs []thaiSessionDoc
}

var (
	thaiPolicyCodeRe  = regexp.MustCompile(`\b(?:HDG-)?([A-Z]{2,4}(?:-[A-Z]{2,4})?[0-9]{0,2}-[0-9]{1,3}[A-Z]?)\b`)
	thaiHeadingCodeRe = regexp.MustCompile(`^(?:HDG-)?([A-Z]{2,4}(?:-[A-Z]{2,4})?[0-9]{0,2}-(?:C[0-9]{1,4}|[0-9]{1,3}[A-Z]?))\s+`)
	thaiFormRefRe     = regexp.MustCompile(`แบบฟอร์ม\s+[A-Z]+-[0-9A-Z]+\s*\(([^)]+)\)`)
	thaiApproverRe    = regexp.MustCompile(`(?:อนุมัติโดย|ผู้อนุมัติคือ|ต้องได้รับอนุมัติ(?:ล่วงหน้า)?จาก|ให้|ต้องให้)(หัวหน้าหน่วยงาน|ผู้อำนวยการฝ่ายทรัพยากรบุคคล|ผู้อำนวยการฝ่าย|ผู้อำนวยการโรงพยาบาลสาขา(?:\s*[123])?|ผู้อำนวยการโรงพยาบาล|ผู้อำนวยการแพทย์|คณะกรรมการบริหารกลุ่ม|หัวหน้าหอผู้ป่วย|พยาบาลตรวจการ)`)
	thaiNotifyUnitRe  = regexp.MustCompile(`(?:โทรแจ้ง|รายงาน|แจ้ง|ติดต่อ|ประสาน)(เจ้าหน้าที่คุ้มครองข้อมูลส่วนบุคคล|ผู้จัดการฝ่ายคุณภาพ|หัวหน้าแม่บ้าน|ช่างอาคาร|วิศวกรชีวการแพทย์|เภสัชกรเวร|ไอทีเฮลป์เดสก์|งานอาชีวอนามัย|งานซักฟอก|งานยานพาหนะ|ศูนย์ส่งต่อ|ฝ่ายบุคคล|ฝ่ายจัดซื้อ|ฝ่ายการเงิน)`)
	thaiSessionRefRe  = regexp.MustCompile(`อ้างอิง:\s*([A-Z]{2,4}(?:-[A-Z]{2,4})?[0-9]{0,2}-(?:C[0-9]{1,4}|[0-9]{1,3}[A-Z]?))\s+(.+)`)
	thaiParenGlossMap = map[string]bool{
		"petty cash":                         true,
		"expense claim":                      true,
		"cash advance":                       true,
		"purchase requisition":               true,
		"his downtime procedure":             true,
		"phishing":                           true,
		"international patient safety goals": true,
		"emergency codes":                    true,
	}
	thaiDocNouns = []string{
		"ใบขอซื้อ",
		"ใบสั่งซื้อ",
		"ใบรับรองแพทย์",
		"ใบกำกับภาษี",
		"ใบเสร็จรับเงิน",
	}
	thaiBranches = []string{"สาขา 1", "สาขา 2", "สาขา 3"}
	// A branch named only as a referral target ("ส่งต่อไปไอซียูสาขา 1") is where cases are transferred,
	// not a branch where this article's rule applies.
	thaiReferralBranchRe = regexp.MustCompile(`(?:ส่งต่อ|ส่งผู้ป่วย)[^.\n]{0,40}?ไป(?:ยัง)?[^.\n]{0,24}?สาขา\s*[123]`)
)

// cleanThaiDocTitle strips document ID prefixes and known redundant English glosses while preserving
// Thai wording and meaningful clinical/enterprise acronyms.
func cleanThaiDocTitle(raw string) string {
	s := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "#"))
	s = thaiHeadingCodeRe.ReplaceAllString(s, "")
	for {
		open := strings.IndexByte(s, '(')
		if open < 0 {
			break
		}
		relClose := strings.IndexByte(s[open:], ')')
		if relClose < 0 {
			break
		}
		inner := strings.ToLower(strings.TrimSpace(s[open+1 : open+relClose]))
		if !thaiParenGlossMap[inner] {
			// Skip past non-gloss parentheticals like (CME/CNEU) or (RM Online) without stripping them.
			prefix := s[:open+relClose+1]
			rest := cleanThaiDocTitleParenOnly(s[open+relClose+1:])
			s = prefix + rest
			break
		}
		s = strings.TrimSpace(s[:open]) + " " + strings.TrimSpace(s[open+relClose+1:])
	}
	return strings.Join(strings.Fields(s), " ")
}

func cleanThaiDocTitleParenOnly(s string) string {
	for open := strings.IndexByte(s, '('); open >= 0; open = strings.IndexByte(s, '(') {
		relClose := strings.IndexByte(s[open:], ')')
		if relClose < 0 {
			break
		}
		inner := strings.ToLower(strings.TrimSpace(s[open+1 : open+relClose]))
		if thaiParenGlossMap[inner] {
			s = strings.TrimSpace(s[:open]) + " " + strings.TrimSpace(s[open+relClose+1:])
			continue
		}
		return s[:open+relClose+1] + cleanThaiDocTitleParenOnly(s[open+relClose+1:])
	}
	return s
}

func stripThaiDocFooter(body string) (string, string) {
	if i := strings.LastIndex(body, "เลขที่เอกสาร HDG-"); i >= 0 {
		code := ""
		tail := body[i+len("เลขที่เอกสาร HDG-"):]
		if m := thaiPolicyCodeRe.FindString(tail); m != "" {
			code = strings.ToUpper(m)
		}
		return strings.TrimSpace(body[:i]), code
	}
	return strings.TrimSpace(body), ""
}

func parseThaiKnowledgeDoc(fileName, content string) thaiDocMeta {
	var meta thaiDocMeta
	upperName := strings.ToUpper(fileName)
	if strings.HasPrefix(upperName, "HDG-") && strings.HasSuffix(strings.ToUpper(fileName), ".MD") {
		rawCode := fileName[4 : len(fileName)-3]
		meta.DocCode = strings.ToUpper(rawCode)
	}

	var bodyLines []string
	inHeaderMeta := false
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if meta.Title == "" && strings.HasPrefix(line, "# ") {
			meta.Title = cleanThaiDocTitle(line[2:])
			inHeaderMeta = true
			continue
		}
		if inHeaderMeta && line == "" {
			continue
		}
		if strings.HasPrefix(line, "- หมวด:") {
			meta.Category = strings.TrimSpace(strings.TrimPrefix(line, "- หมวด:"))
			inHeaderMeta = true
			continue
		}
		if strings.HasPrefix(line, "- หน่วยงาน:") {
			meta.Department = strings.TrimSpace(strings.TrimPrefix(line, "- หน่วยงาน:"))
			inHeaderMeta = true
			continue
		}
		if strings.HasPrefix(line, "- แท็ก:") {
			for _, tag := range strings.Split(strings.TrimPrefix(line, "- แท็ก:"), ",") {
				t := strings.TrimSpace(tag)
				if t == "" {
					continue
				}
				if strings.HasPrefix(strings.ToUpper(t), "HDG-") {
					if meta.DocCode == "" && len(t) > 4 {
						meta.DocCode = strings.ToUpper(t[4:])
					}
					continue
				}
				meta.Tags = append(meta.Tags, t)
			}
			inHeaderMeta = true
			continue
		}
		inHeaderMeta = false
		bodyLines = append(bodyLines, raw)
	}
	cleanBody, footerCode := stripThaiDocFooter(strings.Join(bodyLines, "\n"))
	if meta.DocCode == "" {
		meta.DocCode = footerCode
	}
	meta.Body = cleanBody
	meta.IsStructuredKBDoc = thaiRunePattern.MatchString(meta.Title) &&
		(meta.Category != "" || meta.Department != "" || meta.DocCode != "")
	return meta
}

func parseThaiKnowledgeSession(recs []Record) thaiSessionMeta {
	var firstUser string
	var docs []thaiSessionDoc
	seenTitle := make(map[string]bool)
	var cleanTitles []string

	for _, r := range recs {
		txt := Redact(strings.TrimSpace(r.Text))
		if txt == "" {
			continue
		}
		if r.Role == "user" && firstUser == "" {
			firstUser = txt
		}
		if r.Role == "assistant" {
			lines := strings.Split(txt, "\n")
			var bodyLines []string
			var code, title string
			for _, line := range lines {
				if m := thaiSessionRefRe.FindStringSubmatch(strings.TrimSpace(line)); len(m) == 3 {
					code = strings.ToUpper(m[1])
					title = cleanThaiDocTitle(m[2])
					continue
				}
				bodyLines = append(bodyLines, line)
			}
			cleanBody, fCode := stripThaiDocFooter(strings.Join(bodyLines, "\n"))
			if code == "" {
				code = fCode
			}
			if title != "" {
				docs = append(docs, thaiSessionDoc{Code: code, Title: title, Body: cleanBody})
				if !seenTitle[title] {
					seenTitle[title] = true
					cleanTitles = append(cleanTitles, title)
				}
			}
		}
	}

	var meta thaiSessionMeta
	meta.CitedDocs = docs
	if len(cleanTitles) > 0 {
		meta.Label = "บทสนทนา: " + cleanTitles[0]
		if len(cleanTitles) > 1 {
			meta.Summary = strings.Join(cleanTitles, " · ")
		} else {
			meta.Summary = "บทสนทนาถาม-ตอบเรื่อง " + cleanTitles[0]
		}
		return meta
	}

	clipped := firstUser
	if run := []rune(clipped); len(run) > 56 {
		clipped = strings.TrimSpace(string(run[:56])) + "..."
	}
	if clipped == "" {
		clipped = "ถาม-ตอบพนักงาน"
	}
	meta.Label = "บทสนทนา: " + clipped
	meta.Summary = "บทสนทนาถาม-ตอบพนักงานจากคลังความรู้"
	return meta
}

func emitThaiProseRelations(
	srcID string,
	selfCode string,
	titleAndBody string,
	policyByCode map[string]thaiPolicyRef,
	addNode func(GraphNode),
	addEdge func(src, dst, rel string, weight float64),
) {
	seenEdge := make(map[string]bool)
	emit := func(dst, rel string, weight float64) {
		if dst == "" || dst == srcID {
			return
		}
		key := srcID + "|" + rel + "|" + dst
		if seenEdge[key] {
			return
		}
		seenEdge[key] = true
		addEdge(srcID, dst, rel, weight)
	}

	for _, m := range thaiPolicyCodeRe.FindAllStringSubmatch(titleAndBody, -1) {
		code := m[0]
		if _, exact := policyByCode[code]; !exact {
			code = m[1] // HDG- is the filename prefix, not part of the stored policy code.
		}
		if selfCode != "" && strings.EqualFold(code, selfCode) {
			continue
		}
		if ref, ok := policyByCode[code]; ok && ref.NodeID != "" {
			emit(ref.NodeID, "อ้างอิงระเบียบ", 1.0)
		}
	}

	for _, m := range thaiFormRefRe.FindAllStringSubmatch(titleAndBody, -1) {
		formName := strings.TrimSpace(m[1])
		if formName == "" {
			continue
		}
		if !strings.HasPrefix(formName, "แบบฟอร์ม") {
			formName = "แบบฟอร์ม" + formName
		}
		id := "entity:form:" + shortSHA256(formName)
		addNode(GraphNode{
			ID:      id,
			Kind:    "entity",
			Label:   formName,
			Summary: "แบบฟอร์มปฏิบัติงานขององค์กร",
			Content: formName,
		})
		emit(id, "ใช้แบบฟอร์ม", 0.94)
	}

	for _, docNoun := range thaiDocNouns {
		if strings.Contains(titleAndBody, docNoun) {
			id := "entity:doc:" + shortSHA256(docNoun)
			addNode(GraphNode{
				ID:      id,
				Kind:    "entity",
				Label:   docNoun,
				Summary: "เอกสารปฏิบัติงานขององค์กร",
				Content: docNoun,
			})
			emit(id, "ใช้เอกสาร", 0.90)
		}
	}

	for _, m := range thaiApproverRe.FindAllStringSubmatch(titleAndBody, -1) {
		role := strings.Join(strings.Fields(strings.TrimSpace(m[1])), " ")
		if role == "" {
			continue
		}
		id := "entity:role:" + shortSHA256(role)
		addNode(GraphNode{
			ID:      id,
			Kind:    "entity",
			Label:   role,
			Summary: "ผู้มีอำนาจอนุมัติตามระเบียบ",
			Content: role,
		})
		emit(id, "อนุมัติโดย", 0.93)
	}

	for _, m := range thaiNotifyUnitRe.FindAllStringSubmatch(titleAndBody, -1) {
		unit := strings.Join(strings.Fields(strings.TrimSpace(m[1])), " ")
		if unit == "" {
			continue
		}
		id := "entity:unit:" + shortSHA256(unit)
		addNode(GraphNode{
			ID:      id,
			Kind:    "entity",
			Label:   unit,
			Summary: "หน่วยงานหรือผู้ประสานงาน",
			Content: unit,
		})
		emit(id, "ประสานหรือแจ้งต่อ", 0.91)
	}

	branchScopeText := thaiReferralBranchRe.ReplaceAllString(titleAndBody, "")
	for _, br := range thaiBranches {
		if strings.Contains(branchScopeText, br) {
			id := "entity:branch:" + shortSHA256(br)
			addNode(GraphNode{
				ID:      id,
				Kind:    "entity",
				Label:   br,
				Summary: "สาขาของบริษัท",
				Content: br,
			})
			emit(id, "เกี่ยวข้องกับสาขา", 0.90)
		}
	}
}

// GraphViewStats returns GraphStats enriched with read-only display entities and domain edge samples
// for the Data Factory graph view page only, keeping GraphStats itself minimal for chat calls.
func (s *Store) GraphViewStats(ctx context.Context) (GraphStats, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	stats, err := s.GraphStats(ctx)
	if err != nil {
		return GraphStats{}, err
	}
	db, err := s.openGraphDB()
	if err != nil {
		return GraphStats{}, err
	}
	excluded, err := s.readExclusions()
	if err != nil {
		return GraphStats{}, fmt.Errorf("read exclusions: %w", err)
	}
	var closure graphExclusionClosure
	if len(excluded) > 0 {
		closure, err = s.computeExcludedGraphNodes(ctx, db, excluded)
		if err != nil {
			return GraphStats{}, err
		}
	}
	hidden, err := ownerOnlyNodeIDs(ctx, db)
	if err != nil {
		return GraphStats{}, fmt.Errorf("read owner-only graph nodes: %w", err)
	}
	stats.TopEntities = []CommunityHub{}
	stats.SampleEdges = []GraphEdgeView{}
	// Shared viewers rank and sample without owner-only nodes or their links, so none take a LIMIT slot.
	nodeScope, edgeScope := "1", "1"
	if !OwnerView(ctx) {
		nodeScope, edgeScope = "n.id NOT IN (SELECT id FROM gv_nodes WHERE "+ownerOnlyNodeSQL+")", sharedEdgeSQL
	}

	eNodeRows, err := phiguard.Query(ctx, db, `
		SELECT n.id, n.kind, n.label, n.path, n.summary,
		       (SELECT COUNT(*) FROM gv_edges e WHERE (e.dst_id = n.id OR e.src_id = n.id) AND `+edgeScope+`) AS degree
		FROM gv_nodes n
		WHERE `+nodeScope+` AND (
			n.kind = 'entity'
			OR (n.kind = 'community' AND n.id LIKE 'community:cat:%')
			OR (n.kind = 'file' AND EXISTS (
				SELECT 1 FROM gv_edges e WHERE (e.dst_id = n.id OR e.src_id = n.id) AND e.relation = 'อ้างอิงระเบียบ' AND `+edgeScope+`
			))
		)
		ORDER BY (CASE WHEN n.kind = 'entity' THEN 0 WHEN n.kind = 'community' THEN 1 ELSE 2 END) ASC,
		         degree DESC, n.updated_at DESC
		LIMIT 60`)
	if err != nil {
		return GraphStats{}, fmt.Errorf("query top entities: %w", err)
	}
	seenEntityLabels := make(map[string]bool)
	var entities, cats, policies []CommunityHub
	for eNodeRows.Next() {
		var kind string
		var ent CommunityHub
		if sErr := eNodeRows.Scan(&ent.ID, &kind, &ent.Label, &ent.Path, &ent.Summary, &ent.NodeCount); sErr != nil {
			_ = eNodeRows.Close()
			return GraphStats{}, fmt.Errorf("scan top entity: %w", sErr)
		}
		if len(excluded) > 0 && closure.excludedNodes[ent.ID] {
			continue
		}
		if isFolderOrInternalChip(ent.ID, ent.Label) {
			continue
		}
		lblKey := strings.TrimSpace(ent.Label)
		if seenEntityLabels[lblKey] {
			continue
		}
		seenEntityLabels[lblKey] = true
		switch kind {
		case "entity":
			entities = append(entities, ent)
		case "community":
			cats = append(cats, ent)
		default:
			policies = append(policies, ent)
		}
	}
	if err := eNodeRows.Err(); err != nil {
		_ = eNodeRows.Close()
		return GraphStats{}, fmt.Errorf("iterate top entities: %w", err)
	}
	if err := eNodeRows.Close(); err != nil {
		return GraphStats{}, fmt.Errorf("close top entities: %w", err)
	}
	// Interleave entities, categories, and referenced policies so chips reflect all graph facet types.
	maxBucket := max(len(entities), max(len(cats), len(policies)))
	for i := 0; i < maxBucket && len(stats.TopEntities) < 12; i++ {
		for _, bucket := range [][]CommunityHub{entities, cats, policies} {
			if i < len(bucket) && len(stats.TopEntities) < 12 {
				stats.TopEntities = append(stats.TopEntities, bucket[i])
			}
		}
	}

	edgeSampleRows, err := phiguard.Query(ctx, db, `
		SELECT e.src_id, s.label, e.relation, e.dst_id, d.label, e.weight
		FROM gv_edges e
		JOIN gv_nodes s ON s.id = e.src_id
		JOIN gv_nodes d ON d.id = e.dst_id
		WHERE s.label != '' AND d.label != ''
		  AND e.relation NOT IN ('CONTAINS','BELONGS_TO','USES_AGENT','SIMILAR_TO','CHECKPOINT_OF','REFERENCES','เกี่ยวข้องกับ')
		  AND s.kind NOT IN ('folder','chunk')
		  AND d.kind NOT IN ('folder','chunk')
		  AND (s.kind != 'community' OR s.id LIKE 'community:cat:%')
		  AND (d.kind != 'community' OR d.id LIKE 'community:cat:%')
		  AND `+edgeScope+`
		ORDER BY (CASE
			WHEN e.relation = 'อ้างอิงระเบียบ' THEN 0
			WHEN e.relation = 'อนุมัติโดย' THEN 1
			WHEN e.relation = 'ใช้แบบฟอร์ม' THEN 2
			WHEN e.relation = 'สังกัดหน่วยงาน' THEN 3
			ELSE 4
		END) ASC, e.weight DESC, e.updated_at DESC
		LIMIT 120`)
	if err != nil {
		return GraphStats{}, fmt.Errorf("query sample edges: %w", err)
	}
	seenEdgeKey := make(map[string]bool)
	buckets := make(map[string][]GraphEdgeView)
	var relOrder []string
	for edgeSampleRows.Next() {
		var ev GraphEdgeView
		if sErr := edgeSampleRows.Scan(&ev.SrcID, &ev.SrcLabel, &ev.Relation, &ev.DstID, &ev.DstLabel, &ev.Weight); sErr != nil {
			_ = edgeSampleRows.Close()
			return GraphStats{}, fmt.Errorf("scan sample edge: %w", sErr)
		}
		if hidden[ev.SrcID] || hidden[ev.DstID] || (len(excluded) > 0 && (closure.excludedNodes[ev.SrcID] || closure.excludedNodes[ev.DstID])) {
			continue
		}
		if !isDomainRelation(ev.Relation) || isFolderOrInternalChip(ev.DstID, ev.DstLabel) || isFolderOrInternalChip(ev.SrcID, ev.SrcLabel) {
			continue
		}
		dedup := strings.TrimSpace(ev.SrcLabel) + "|" + ev.Relation + "|" + strings.TrimSpace(ev.DstLabel)
		if seenEdgeKey[dedup] {
			continue
		}
		seenEdgeKey[dedup] = true
		if _, exists := buckets[ev.Relation]; !exists {
			relOrder = append(relOrder, ev.Relation)
		}
		buckets[ev.Relation] = append(buckets[ev.Relation], ev)
	}
	if err := edgeSampleRows.Err(); err != nil {
		_ = edgeSampleRows.Close()
		return GraphStats{}, fmt.Errorf("iterate sample edges: %w", err)
	}
	if err := edgeSampleRows.Close(); err != nil {
		return GraphStats{}, fmt.Errorf("close sample edges: %w", err)
	}
	// Round-robin across relation types and distinct source nodes first.
	usedSrc := make(map[string]bool)
	for pass := 0; pass < 2 && len(stats.SampleEdges) < 12; pass++ {
		for prog := true; prog && len(stats.SampleEdges) < 12; {
			prog = false
			for _, rel := range relOrder {
				var remaining []GraphEdgeView
				picked := false
				for _, ev := range buckets[rel] {
					if !picked && (pass == 1 || !usedSrc[ev.SrcID]) {
						stats.SampleEdges = append(stats.SampleEdges, ev)
						usedSrc[ev.SrcID] = true
						picked = true
						prog = true
						continue
					}
					remaining = append(remaining, ev)
				}
				buckets[rel] = remaining
				if len(stats.SampleEdges) >= 12 {
					break
				}
			}
		}
	}
	return stats, nil
}

// GraphViewNode is one node of the Data Factory graph page; it never carries content.
type GraphViewNode struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Type      string `json:"type"`
	Label     string `json:"label"`
	Path      string `json:"path,omitempty"`
	Summary   string `json:"summary,omitempty"`
	Degree    int    `json:"degree"`
	UpdatedAt string `json:"updated_at"`
}

// GraphViewEdge is one link of the Data Factory graph page.
type GraphViewEdge struct {
	Src       string  `json:"src"`
	Dst       string  `json:"dst"`
	Relation  string  `json:"relation"`
	Weight    float64 `json:"weight"`
	UpdatedAt string  `json:"updated_at"`
}

// GraphViewOptions selects the slice of the graph to return. IDs switches from the
// top-by-links overview to "these nodes and their direct neighbours" (one-hop expand).
type GraphViewOptions struct {
	Limit int
	IDs   []string
}

// GraphViewResult is the payload of GET /api/v2/ai/data-factory/graph/view.
type GraphViewResult struct {
	Nodes   []GraphViewNode `json:"nodes"`
	Edges   []GraphViewEdge `json:"edges"`
	Total   int             `json:"total"` // nodes this viewer may see, before Limit
	LastRun *PipelineRun    `json:"last_run,omitempty"`
}

const (
	graphViewDefaultLimit = 1500
	graphViewMaxLimit     = 6000
	graphViewMaxIDs       = 50
	graphViewMaxExpand    = 200
)

var graphEntityPrefixTypes = map[string]string{
	"person": "person", "emp": "person", "employee": "person", "staff": "person", "user": "person",
	"dept": "department", "department": "department", "org": "department",
	"doc": "document", "form": "document", "policy": "document",
	"product": "product", "item": "product", "sku": "product",
	"customer": "customer", "cust": "customer",
	"vendor": "vendor", "supplier": "vendor",
	"account": "account", "acct": "account", "gl": "account",
}

// Ordered: "ผู้ขาย" must win over the generic person words.
var graphEntityThaiTypes = []struct{ word, typ string }{
	{"ผู้ขาย", "vendor"}, {"ผู้จำหน่าย", "vendor"}, {"คู่ค้า", "vendor"},
	{"ลูกค้า", "customer"},
	{"หน่วยงาน", "department"}, {"ฝ่าย", "department"}, {"แผนก", "department"},
	{"สินค้า", "product"}, {"ผลิตภัณฑ์", "product"},
	{"บัญชี", "account"},
	{"แบบฟอร์ม", "document"}, {"เอกสาร", "document"}, {"ระเบียบ", "document"},
	{"บุคคล", "person"}, {"พนักงาน", "person"},
}

// GraphNodeType maps a stored node to one of the eight display types of the graph page:
// person, department, document, product, customer, vendor, account, other.
func GraphNodeType(kind, id, summary string) string {
	switch kind {
	case "file", "ocr", "chunk", "dataset":
		return "document"
	case "entity":
		if parts := strings.SplitN(id, ":", 3); len(parts) == 3 {
			if t, ok := graphEntityPrefixTypes[strings.ToLower(parts[1])]; ok {
				return t
			}
		}
		for _, m := range graphEntityThaiTypes {
			if strings.Contains(summary, m.word) {
				return m.typ
			}
		}
	}
	return "other"
}

// GraphView returns the nodes and links the graph page draws. Hidden nodes (the exclusion
// closure and, for a shared viewer, owner-only nodes) are dropped here, on the server, together with every link that
// touches one. It is read-only.
func (s *Store) GraphView(ctx context.Context, opts GraphViewOptions) (GraphViewResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	db, err := s.openGraphDB()
	if err != nil {
		return GraphViewResult{}, err
	}
	excluded, err := s.readExclusions()
	if err != nil {
		return GraphViewResult{}, fmt.Errorf("read exclusions: %w", err)
	}
	var closure graphExclusionClosure
	if len(excluded) > 0 {
		if closure, err = s.computeExcludedGraphNodes(ctx, db, excluded); err != nil {
			return GraphViewResult{}, err
		}
	}
	shared := !OwnerView(ctx)
	hiddenIDs, err := ownerOnlyNodeIDs(ctx, db)
	if err != nil {
		return GraphViewResult{}, fmt.Errorf("read hidden graph nodes: %w", err)
	}
	hidden := func(id, kind string) bool {
		return hiddenIDs[id] || (shared && ownerOnlyNode(id, kind)) || closure.excludedNodes[id]
	}
	// sharedEdge keeps a shared viewer's expansion and degrees free of links to owner-only nodes.
	sharedEdge := "1"
	if shared {
		sharedEdge = sharedEdgeSQL
	}

	limit := opts.Limit
	if limit <= 0 {
		limit = graphViewDefaultLimit
	}
	limit = min(limit, graphViewMaxLimit)
	ids := opts.IDs
	if len(ids) > graphViewMaxIDs {
		ids = ids[:graphViewMaxIDs]
	}

	res := GraphViewResult{Nodes: []GraphViewNode{}, Edges: []GraphViewEdge{}}
	if runs, rErr := s.ListPipelineRuns(ctx, 1); rErr == nil && len(runs) > 0 {
		res.LastRun = &runs[0]
	}

	// want == nil means the overview: every visible node, most linked first, up to limit.
	var want map[string]bool
	if len(ids) > 0 {
		want = make(map[string]bool, len(ids))
		args := make([]any, 0, 2*len(ids))
		for _, id := range ids {
			want[id] = true
			args = append(args, gateNodeID(id))
		}
		in := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
		rows, qErr := phiguard.Query(ctx, db, `SELECT src_id, dst_id FROM gv_edges e WHERE (src_id IN (`+in+`) OR dst_id IN (`+in+`)) AND `+sharedEdge+` ORDER BY weight DESC`, append(args, args...)...)
		if qErr != nil {
			return GraphViewResult{}, fmt.Errorf("query graph neighbours: %w", qErr)
		}
		for rows.Next() {
			var src, dst string
			if sErr := rows.Scan(&src, &dst); sErr != nil {
				_ = rows.Close()
				return GraphViewResult{}, fmt.Errorf("scan graph neighbour: %w", sErr)
			}
			if len(want) < len(ids)+graphViewMaxExpand {
				want[src], want[dst] = true, true
			}
		}
		if cErr := rows.Close(); cErr != nil {
			return GraphViewResult{}, fmt.Errorf("close graph neighbours: %w", cErr)
		}
	}

	nodeRows, err := phiguard.Query(ctx, db, `
		SELECT n.id, n.kind, n.label, n.path, n.summary, n.updated_at,
		       (SELECT COUNT(*) FROM gv_edges e WHERE e.src_id = n.id AND `+sharedEdge+`) + (SELECT COUNT(*) FROM gv_edges e WHERE e.dst_id = n.id AND `+sharedEdge+`) AS degree
		FROM gv_nodes n
		ORDER BY degree DESC, n.id ASC`)
	if err != nil {
		return GraphViewResult{}, fmt.Errorf("query graph nodes: %w", err)
	}
	visible := make(map[string]bool)
	sent := make(map[string]bool)
	for nodeRows.Next() {
		var n GraphViewNode
		if sErr := nodeRows.Scan(&n.ID, &n.Kind, &n.Label, &n.Path, &n.Summary, &n.UpdatedAt, &n.Degree); sErr != nil {
			_ = nodeRows.Close()
			return GraphViewResult{}, fmt.Errorf("scan graph node: %w", sErr)
		}
		if hidden(n.ID, n.Kind) {
			continue
		}
		visible[n.ID] = true
		res.Total++
		if want != nil && !want[n.ID] || want == nil && len(res.Nodes) >= limit {
			continue
		}
		n.Type = GraphNodeType(n.Kind, n.ID, n.Summary)
		sent[n.ID] = true
		res.Nodes = append(res.Nodes, n)
	}
	if err := nodeRows.Close(); err != nil {
		return GraphViewResult{}, fmt.Errorf("close graph nodes: %w", err)
	}

	// Overview: links between sent nodes. Expand: every link of a sent node whose other end
	// is visible, so the page can join new nodes to the ones it already holds.
	// Legacy links stay owner-only even once both ends are rebuilt from shared sources.
	edgeRows, err := phiguard.Query(ctx, db, `SELECT src_id, dst_id, relation, weight, updated_at FROM gv_edges e WHERE `+sharedEdge)
	if err != nil {
		return GraphViewResult{}, fmt.Errorf("query graph edges: %w", err)
	}
	for edgeRows.Next() {
		var e GraphViewEdge
		if sErr := edgeRows.Scan(&e.Src, &e.Dst, &e.Relation, &e.Weight, &e.UpdatedAt); sErr != nil {
			_ = edgeRows.Close()
			return GraphViewResult{}, fmt.Errorf("scan graph edge: %w", sErr)
		}
		if !visible[e.Src] || !visible[e.Dst] {
			continue
		}
		if want == nil && sent[e.Src] && sent[e.Dst] || want != nil && (sent[e.Src] || sent[e.Dst]) {
			res.Edges = append(res.Edges, e)
		}
	}
	if err := edgeRows.Close(); err != nil {
		return GraphViewResult{}, fmt.Errorf("close graph edges: %w", err)
	}
	return res, nil
}

// upgradeLegacyThaiKnowledgeNodes gives the owner the Thai titles, categories, departments and policy links that
// pre-split raw HDG-*.md file rows held, from their stored content. Everything it writes is owner-only, it
// overwrites only owner-only file rows and deletes nothing; a shared row of the same ID is left as it is.
func upgradeLegacyThaiKnowledgeNodes(ctx context.Context, db *sql.DB) {
	rows, err := db.QueryContext(ctx,
		`SELECT id, label, content FROM gv_nodes WHERE kind='file' AND owner_legacy=1 AND UPPER(label) LIKE 'HDG-%.MD'`)
	if err != nil {
		return
	}
	type parsedItem struct {
		id   string
		meta thaiDocMeta
	}
	var parsed []parsedItem
	policyByCode := make(map[string]thaiPolicyRef)
	for rows.Next() {
		var id, label, content string
		// The gate decides what is kept, before any title, category or entity is derived; masking does not.
		if rows.Scan(&id, &label, &content) != nil || content == "" || holdsPatientData(label+"\n"+content) {
			continue
		}
		meta := parseThaiKnowledgeDoc(label, Redact(content))
		if !meta.IsStructuredKBDoc {
			continue
		}
		parsed = append(parsed, parsedItem{id: id, meta: meta})
		if meta.DocCode != "" {
			registerThaiPolicy(policyByCode, thaiPolicyRef{Code: meta.DocCode, Title: meta.Title, NodeID: id})
		}
	}
	_ = rows.Close()
	if len(parsed) == 0 {
		return
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	defer func() { _ = tx.Rollback() }()
	nowStr := time.Now().UTC().Format(time.RFC3339)
	addNode := func(n GraphNode) {
		embBlob := encodeFloat32Vec(ComputeHashVector(n.Label, n.Summary+" "+n.Content))
		tokEst := int(estimateTokens(n.Label + " " + n.Summary + " " + n.Content))
		_, _ = phiguard.Exec(ctx, tx, `
			INSERT INTO gv_nodes(id, kind, label, path, source, content, summary, mtime, size, sha256, token_est, embedding, embed_mode, updated_at, owner_legacy)
			VALUES(?, ?, ?, ?, ?, ?, ?, 0, 0, '', ?, ?, 'hash256', ?, 1)
			ON CONFLICT(id) DO NOTHING`,
			gateNodeID(n.ID), n.Kind, n.Label, n.Path, n.Source, n.Content, n.Summary, tokEst, phiguard.Opaque(embBlob), nowStr)
	}
	addEdge := func(src, dst, rel string, weight float64) {
		if src == "" || dst == "" || src == dst {
			return
		}
		_, _ = phiguard.Exec(ctx, tx, `
			INSERT INTO gv_edges(src_id, dst_id, relation, weight, updated_at, owner_legacy)
			VALUES(?, ?, ?, ?, ?, 1)
			ON CONFLICT(src_id, dst_id, relation) DO NOTHING`,
			gateNodeID(src), gateNodeID(dst), rel, weight, nowStr)
	}
	for _, it := range parsed {
		summary := it.meta.Title
		if it.meta.Category != "" {
			summary = it.meta.Title + " · " + it.meta.Category
		}
		_, _ = phiguard.Exec(ctx, tx, `UPDATE gv_nodes SET label=?, source=?, summary=?, updated_at=? WHERE id=? AND owner_legacy=1`,
			it.meta.Title, it.meta.Department, summary, nowStr, gateNodeID(it.id))
		if it.meta.Category != "" {
			catID := "community:cat:" + shortSHA256(it.meta.Category)
			addNode(GraphNode{ID: catID, Kind: "community", Label: it.meta.Category, Summary: "หมวดความรู้: " + it.meta.Category, Content: it.meta.Category})
			addEdge(it.id, catID, "อยู่ในหมวด", 0.92)
		}
		if it.meta.Department != "" {
			deptID := "entity:dept:" + shortSHA256(it.meta.Department)
			addNode(GraphNode{ID: deptID, Kind: "entity", Label: it.meta.Department, Summary: "หน่วยงานเจ้าของระเบียบปฏิบัติ", Content: it.meta.Department})
			addEdge(it.id, deptID, "สังกัดหน่วยงาน", 0.95)
		}
		emitThaiProseRelations(it.id, it.meta.DocCode, it.meta.Title+"\n"+it.meta.Body, policyByCode, addNode, addEdge)
	}
	_ = tx.Commit()
}
