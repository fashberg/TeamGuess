package api

// MCP moderation tools (staff only, mcp.go): thin adapters onto the moderation endpoints under /api/admin –
// question review (player questions and family question suggestions), question reports and the family
// moderation queue. They run with the connection's principal, so the endpoints' own checks apply: requireStaff
// (403 admin_mode_off until the admin_mode tool switched admin mode on), moderator vs admin rights, the family
// visibility filter for moderators and the "reason required" rules for rejections.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/teamguess/backend/internal/store"
)

// modQuestionKeep: question fields an assistant needs (no storage keys, no ranking internals).
var modQuestionKeep = []string{"id", "category", "target", "sourceLang", "textDe", "textEn", "status", "statusReason", "creatorId",
	"creatorName", "suggestedBy", "suggestionStatus", "answerType", "createdAt", "activatedAt", "deactivatedAt", "deletedAt",
	"purgeAt", "plays", "correct", "skips", "accuracy", "skipRate", "thread", "autoOverlap", "mature"}

// trimModQuestion keeps modQuestionKeep and replaces image/media keys by flags.
func trimModQuestion(q map[string]any) map[string]any {
	if q == nil {
		return nil
	}
	out := map[string]any{}
	for _, k := range modQuestionKeep {
		if v, ok := q[k]; ok {
			out[k] = v
		}
	}
	if img, _ := q["image"].(string); img != "" {
		out["hasImage"] = true
	}
	if opts, ok := q["options"].([]any); ok {
		list := make([]map[string]any, 0, len(opts))
		for _, o := range opts {
			om, ok := o.(map[string]any)
			if !ok {
				continue
			}
			row := map[string]any{}
			for k, v := range om {
				switch k {
				case "media":
					row["hasImage"] = v != nil && v != ""
				case "photo":
					row["hasPhoto"] = v != nil && v != ""
				default:
					row[k] = v
				}
			}
			list = append(list, row)
		}
		out["options"] = list
	}
	return out
}

func trimModQuestions(list []map[string]any) []map[string]any {
	out := make([]map[string]any, 0, len(list))
	for _, q := range list {
		out = append(out, trimModQuestion(q))
	}
	return out
}

func clampLimit(v, def, max int) int {
	if v <= 0 {
		return def
	}
	if v > max {
		return max
	}
	return v
}

// ---- overview ----

func toolModerationOverview(m *mcpSession, _ json.RawMessage) (any, error) {
	var resp struct {
		Tenants []map[string]any `json:"tenants"`
	}
	if err := m.call("GET", "/api/admin/overview", nil, &resp); err != nil {
		return nil, err
	}
	for _, c := range resp.Tenants {
		if c["tenantId"] != m.t.ID.String() {
			continue
		}
		out := map[string]any{
			"questionsToReview": c["pendingReview"],   // list_questions_to_review (incl. suggestions after the AI check)
			"openSuggestions":   c["openSuggestions"], // list_family_questions status=moderate
			"openReports":       c["openReports"],     // questions with open reports: list_reports
			"edition":           m.t.Edition,
		}
		if m.t.IsFamily() {
			out["familyQueue"] = c["familyPending"] // family_moderation_queue
		}
		return out, nil
	}
	return nil, errors.New("no overview for this tenant")
}

// ---- questions ----

func toolListQuestionsToReview(m *mcpSession, args json.RawMessage) (any, error) {
	var in struct {
		Status string `json:"status"`
		Query  string `json:"query"`
		Offset int    `json:"offset"`
		Limit  int    `json:"limit"`
	}
	if err := parseArgs(args, &in); err != nil {
		return nil, err
	}
	switch in.Status {
	case "":
		in.Status = "review"
	case "all":
		in.Status = ""
	case "review", "pending", "active", "deactivated", "rejected":
	default:
		return nil, errors.New("invalid arguments: unknown status")
	}
	q := url.Values{"status": {in.Status}, "q": {in.Query}, "offset": {strconv.Itoa(max(in.Offset, 0))},
		"limit": {strconv.Itoa(clampLimit(in.Limit, 25, 100))}}
	var resp struct {
		Questions []map[string]any `json:"questions"`
		Total     int              `json:"total"`
	}
	if err := m.call("GET", "/api/admin/questions?"+q.Encode(), nil, &resp); err != nil {
		return nil, err
	}
	return map[string]any{"total": resp.Total, "questions": trimModQuestions(resp.Questions)}, nil
}

func toolListFamilyQuestions(m *mcpSession, args json.RawMessage) (any, error) {
	var in struct {
		Status string `json:"status"`
		Query  string `json:"query"`
		Sort   string `json:"sort"`
		Dir    string `json:"dir"`
		Offset int    `json:"offset"`
		Limit  int    `json:"limit"`
	}
	if err := parseArgs(args, &in); err != nil {
		return nil, err
	}
	if in.Status == "" {
		in.Status = "moderate"
	}
	q := url.Values{"status": {in.Status}, "q": {in.Query}, "offset": {strconv.Itoa(max(in.Offset, 0))},
		"limit": {strconv.Itoa(clampLimit(in.Limit, 25, 100))}}
	if in.Sort != "" {
		q.Set("sort", in.Sort)
	}
	if in.Dir != "" {
		q.Set("dir", in.Dir)
	}
	var resp struct {
		Questions []map[string]any `json:"questions"`
		Total     int              `json:"total"`
		Counts    map[string]any   `json:"counts"`
	}
	if err := m.call("GET", "/api/admin/company-questions?"+q.Encode(), nil, &resp); err != nil {
		return nil, err
	}
	return map[string]any{"total": resp.Total, "counts": resp.Counts, "questions": trimModQuestions(resp.Questions)}, nil
}

// adminQuestion: GET /api/admin/questions/{id} → question (raw), AI moderation log, thread.
func (m *mcpSession) adminQuestion(id uuid.UUID) (map[string]any, error) {
	var out map[string]any
	if err := m.call("GET", "/api/admin/questions/"+id.String(), nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func toolGetQuestion(m *mcpSession, args json.RawMessage) (any, error) {
	var raw map[string]json.RawMessage
	if err := parseArgs(args, &raw); err != nil {
		return nil, err
	}
	id, err := needID(raw, "questionId")
	if err != nil {
		return nil, err
	}
	res, err := m.adminQuestion(id)
	if err != nil {
		return nil, err
	}
	q, _ := res["question"].(map[string]any)
	if q["category"] == "company" {
		// family/company question: resolved answer options (person names …) and the auto-question overlap
		var cv struct {
			Question map[string]any `json:"question"`
		}
		if err := m.call("GET", "/api/admin/company-questions/"+id.String(), nil, &cv); err == nil && cv.Question != nil {
			q = cv.Question
		}
	}
	out := map[string]any{"question": trimModQuestion(q), "messages": res["messages"], "threadState": res["threadState"]}
	if log, ok := res["moderation"].([]any); ok && len(log) > 0 {
		out["aiReview"] = log // AI moderation verdicts and reasons, newest first
	}
	return out, nil
}

func toolModerateQuestion(m *mcpSession, args json.RawMessage) (any, error) {
	var raw map[string]json.RawMessage
	if err := parseArgs(args, &raw); err != nil {
		return nil, err
	}
	id, err := needID(raw, "questionId")
	if err != nil {
		return nil, err
	}
	var in struct {
		Action  string    `json:"action"`
		Reason  string    `json:"reason"`
		Message string    `json:"message"`
		Mature  *flexBool `json:"mature"`
	}
	if err := parseArgs(args, &in); err != nil {
		return nil, err
	}
	in.Reason, in.Message = strings.TrimSpace(in.Reason), strings.TrimSpace(in.Message)
	switch in.Action {
	case "set_mature":
		if in.Mature == nil {
			return nil, errors.New("invalid arguments: set_mature needs mature (true/false)")
		}
	case "reject":
		if in.Reason == "" {
			return nil, mcpCallError{status: 400, code: "reason_required"}
		}
	case "comment":
		if in.Message == "" {
			return nil, errors.New("invalid arguments: comment needs a message")
		}
	case "approve", "deactivate":
	default:
		return nil, errors.New("invalid arguments: action must be approve, reject, deactivate, comment or set_mature")
	}
	cur, err := m.adminQuestion(id) // also the admin mode / existence check
	if err != nil {
		return nil, err
	}
	q, _ := cur["question"].(map[string]any)
	base := "/api/admin/questions/" + id.String()
	out := map[string]any{"ok": true, "questionId": id, "action": in.Action}
	var resp map[string]any
	if in.Mature != nil { // 14+ flag (family edition): set first, independent of the decision
		if err := m.call("POST", base+"/status", map[string]any{"mature": bool(*in.Mature)}, &resp); err != nil {
			return nil, err
		}
		out["mature"] = bool(*in.Mature)
	}
	switch in.Action {
	case "set_mature":
		out["status"] = q["status"]
	case "approve":
		switch {
		case in.Message != "": // approval note to the creator/suggester, same transition
			err = m.call("POST", base+"/messages", map[string]any{"body": in.Message, "action": "approve"}, &resp)
		case q["category"] == "company": // like the admin UI: activate (+ accept a suggestion, points)
			err = m.call("PATCH", "/api/admin/company-questions/"+id.String(), map[string]any{"active": true}, &resp)
		default:
			err = m.call("POST", base+"/status", map[string]any{"status": "active"}, &resp)
		}
		out["status"] = "active"
	case "reject":
		// the reason goes to the creator/suggester as a message in the question's thread
		err = m.call("POST", base+"/status", map[string]any{"status": "rejected", "reason": in.Reason}, &resp)
		out["status"] = "rejected"
	case "deactivate":
		if q["suggestionStatus"] == "pending" {
			return nil, errors.New("this is an open suggestion – use action reject with a reason (shown to the suggester) instead of deactivate")
		}
		if err = m.call("POST", base+"/status", map[string]any{"status": "deactivated"}, &resp); err == nil && in.Message != "" {
			err = m.call("POST", base+"/messages", map[string]any{"body": in.Message, "action": "comment"}, &resp)
		}
		out["status"] = "deactivated"
	case "comment":
		err = m.call("POST", base+"/messages", map[string]any{"body": in.Message, "action": "comment"}, &resp)
		out["status"] = q["status"]
	}
	if err != nil {
		return nil, err
	}
	if msg, ok := resp["message"]; ok {
		out["message"] = msg
	}
	return out, nil
}

// ---- reports ----

// reportGroups: GET /api/admin/reports?status=open|resolved.
func (m *mcpSession) reportGroups(resolved bool) ([]map[string]any, int, error) {
	status := "open"
	if resolved {
		status = "resolved"
	}
	var resp struct {
		Groups    []map[string]any `json:"groups"`
		OpenCount int              `json:"openCount"`
	}
	if err := m.call("GET", "/api/admin/reports?status="+status, nil, &resp); err != nil {
		return nil, 0, err
	}
	return resp.Groups, resp.OpenCount, nil
}

// findReport: the group (and the row) of a report among the open, then the resolved reports.
func (m *mcpSession) findReport(id uuid.UUID) (group, row map[string]any, err error) {
	for _, resolved := range []bool{false, true} {
		groups, _, err := m.reportGroups(resolved)
		if err != nil {
			return nil, nil, err
		}
		for _, g := range groups {
			reports, _ := g["reports"].([]any)
			for _, r := range reports {
				if rm, ok := r.(map[string]any); ok && rm["id"] == id.String() {
					return g, rm, nil
				}
			}
		}
	}
	return nil, nil, mcpCallError{status: 404, code: "not_found"}
}

func toolListReports(m *mcpSession, args json.RawMessage) (any, error) {
	var in struct {
		Status string `json:"status"`
		Limit  int    `json:"limit"`
	}
	if err := parseArgs(args, &in); err != nil {
		return nil, err
	}
	if in.Status != "" && in.Status != "open" && in.Status != "resolved" {
		return nil, errors.New("invalid arguments: status must be open or resolved")
	}
	groups, open, err := m.reportGroups(in.Status == "resolved")
	if err != nil {
		return nil, err
	}
	limit := clampLimit(in.Limit, 30, 200)
	out := map[string]any{"openQuestions": open, "total": len(groups), "truncated": len(groups) > limit}
	if len(groups) > limit {
		groups = groups[:limit]
	}
	out["groups"] = groups
	return out, nil
}

func toolGetReport(m *mcpSession, args json.RawMessage) (any, error) {
	var raw map[string]json.RawMessage
	if err := parseArgs(args, &raw); err != nil {
		return nil, err
	}
	id, err := needID(raw, "reportId")
	if err != nil {
		return nil, err
	}
	group, row, err := m.findReport(id)
	if err != nil {
		return nil, err
	}
	var thread map[string]any
	if err := m.call("GET", "/api/admin/reports/"+id.String()+"/messages", nil, &thread); err != nil {
		return nil, err
	}
	return map[string]any{"report": row, "question": group, "threadState": thread["state"], "messages": thread["messages"]}, nil
}

func toolHandleReport(m *mcpSession, args json.RawMessage) (any, error) {
	var in struct {
		Action    string    `json:"action"`
		ReportID  string    `json:"reportId"`
		Key       string    `json:"key"`
		Message   string    `json:"message"`
		Justified *flexBool `json:"justified"`
	}
	if err := parseArgs(args, &in); err != nil {
		return nil, err
	}
	in.Message = strings.TrimSpace(in.Message)
	var rid uuid.UUID
	if in.ReportID != "" {
		var err error
		if rid, err = uuid.Parse(in.ReportID); err != nil {
			return nil, errors.New("invalid arguments: reportId must be a uuid")
		}
	}
	out := map[string]any{"ok": true, "action": in.Action}
	reply := func() error {
		var resp map[string]any
		if err := m.call("POST", "/api/admin/reports/"+rid.String()+"/messages", map[string]any{"body": in.Message}, &resp); err != nil {
			return err
		}
		out["message"] = resp["message"]
		return nil
	}
	switch in.Action {
	case "reply":
		if rid == uuid.Nil || in.Message == "" {
			return nil, errors.New("invalid arguments: reply needs reportId and message")
		}
		if err := reply(); err != nil {
			return nil, err
		}
		return out, nil
	case "dismiss", "confirm":
	default:
		return nil, errors.New("invalid arguments: action must be reply, dismiss or confirm")
	}
	key := in.Key
	if key == "" {
		if rid == uuid.Nil {
			return nil, errors.New("invalid arguments: give reportId (or the question key from list_reports)")
		}
		g, _, err := m.findReport(rid)
		if err != nil {
			return nil, err
		}
		key, _ = g["key"].(string)
	}
	if in.Message != "" {
		if rid == uuid.Nil {
			return nil, errors.New("invalid arguments: a message needs the reportId of the reporter to write to")
		}
		if err := reply(); err != nil {
			return nil, err
		}
	}
	var resp map[string]any
	body := map[string]any{"key": key, "action": in.Action}
	if in.Justified != nil {
		body["justified"] = bool(*in.Justified)
	}
	if err := m.call("POST", "/api/admin/reports/resolve", body, &resp); err != nil {
		return nil, err
	}
	out["key"], out["questionOffline"] = key, resp["offline"]
	out["justified"], out["rewardedReporters"], out["rewardPoints"] = resp["justified"], resp["rewarded"], resp["rewardPoints"]
	return out, nil
}

// ---- family moderation queue ----

var errNoFamilyQueue = errors.New("the family moderation queue exists only in family edition tenants – this tenant has none")

func toolFamilyModerationQueue(m *mcpSession, args json.RawMessage) (any, error) {
	var in struct {
		View string `json:"view"`
	}
	if err := parseArgs(args, &in); err != nil {
		return nil, err
	}
	if !m.t.IsFamily() {
		return nil, errNoFamilyQueue
	}
	switch in.View {
	case "", "open":
		var out map[string]any
		err := m.call("GET", "/api/admin/family-moderation", nil, &out)
		return out, err
	case "rejected":
		var out map[string]any
		err := m.call("GET", "/api/admin/family-moderation/rejected", nil, &out)
		return out, err
	}
	return nil, errors.New("invalid arguments: view must be open or rejected")
}

var familyModTypes = []string{"person", "relation", "claim"}

func toolModerateFamilyEntry(m *mcpSession, args json.RawMessage) (any, error) {
	var in struct {
		Action string `json:"action"`
		Type   string `json:"type"`
		ID     string `json:"id"`
		Reason string `json:"reason"`
		Items  []struct {
			Type string `json:"type"`
			ID   string `json:"id"`
		} `json:"items"`
	}
	if err := parseArgs(args, &in); err != nil {
		return nil, err
	}
	if !m.t.IsFamily() {
		return nil, errNoFamilyQueue
	}
	base := "/api/admin/family-moderation"
	var out map[string]any
	switch in.Action {
	case "approve", "reject", "restore":
		id, err := uuid.Parse(in.ID)
		if err != nil {
			return nil, errors.New("invalid arguments: id must be a uuid")
		}
		if in.Action == "restore" {
			err = m.call("POST", base+"/rejected/"+id.String()+"/restore", nil, &out)
			return out, err
		}
		if !contains(familyModTypes, in.Type) {
			return nil, errors.New("invalid arguments: type must be person, relation or claim")
		}
		var body any
		if in.Action == "reject" {
			if strings.TrimSpace(in.Reason) == "" {
				return nil, mcpCallError{status: 400, code: "reason_required"}
			}
			body = map[string]any{"reason": in.Reason}
		}
		err = m.call("POST", base+"/"+in.Type+"/"+id.String()+"/"+in.Action, body, &out)
		return out, err
	case "approve_all":
		items := []map[string]any{}
		for _, it := range in.Items {
			id, err := uuid.Parse(it.ID)
			if err != nil || !contains(familyModTypes, it.Type) {
				return nil, errors.New("invalid arguments: items need type (person|relation|claim) and id")
			}
			items = append(items, map[string]any{"type": it.Type, "id": id})
		}
		if len(items) == 0 {
			return nil, errors.New("invalid arguments: approve_all needs the items (type + id from family_moderation_queue) the user agreed to")
		}
		err := m.call("POST", base+"/approve-all", map[string]any{"items": items}, &out)
		return out, err
	}
	return nil, errors.New("invalid arguments: action must be approve, reject, approve_all or restore")
}

// ---- tool definitions ----

func mcpModerationTools() []mcpTool {
	limit := jsInt("Page size (default 25, max 100)", 1, 100)
	offset := jsInt("Number of entries to skip (paging)", 0, 100000)
	confirm := " Confirm with the user before rejecting; the reason is required and is shown to the creator/suggester."
	return []mcpTool{
		{Name: "moderation_overview", Title: "Moderation overview", ReadOnly: true, Staff: true, run: toolModerationOverview,
			CompanyDescription: "Moderators/admins (admin mode on): what needs attention – counts of questions awaiting " +
				"review, open company question suggestions by players and questions with open reports (wrong questions/" +
				"facts). Start here, then use the matching list tool.",
			Description: "Moderators/admins (admin mode on): what needs attention – counts of questions awaiting review, " +
				"open family question suggestions by players, questions with open reports (wrong questions/facts) and, " +
				"in family tenants, the family moderation queue (new persons/relations, claims, disputes). Start here, " +
				"then use the matching list tool.",
			Schema: jsObj(map[string]any{})},
		{Name: "list_questions_to_review", Title: "List questions to review", ReadOnly: true, Staff: true, run: toolListQuestionsToReview,
			CompanyDescription: "Moderators/admins: player-written questions and company question suggestions by status " +
				"(default review = waiting for a moderator after the AI check). Returns ids, texts DE/EN, answer options, " +
				"creator / suggester, status reason, conversation summary and autoOverlap (repeats an automatic question). " +
				"Details with get_question, decisions with moderate_question.",
			Description: "Moderators/admins: player-written questions and family question suggestions by status (default " +
				"review = waiting for a moderator after the AI check). Returns ids, texts DE/EN, answer options, creator / " +
				"suggester, status reason, conversation summary and autoOverlap (repeats an automatic question). Details " +
				"with get_question, decisions with moderate_question.",
			Schema: jsObj(map[string]any{
				"status": jsEnum("Status filter (default review)", "review", "pending", "active", "deactivated", "rejected", "all"),
				"query":  jsStr("Search in texts and creator name"),
				"offset": offset, "limit": limit})},
		{Name: "list_family_questions", Edition: store.EditionFamily, Title: "List family questions", ReadOnly: true, Staff: true, run: toolListFamilyQuestions,
			Description: "Moderators/admins: the family questions (staff-written and suggested by players) with paging, " +
				"filter and search. status moderate (default) = open player suggestions and questions still in review; " +
				"active, inactive, deleted, all. Returns {total, counts per status, questions} with resolved answer options " +
				"and the suggester. Decide with moderate_question.",
			Schema: jsObj(map[string]any{
				"status": jsEnum("Status group (default moderate)", "moderate", "active", "inactive", "deleted", "all"),
				"query":  jsStr("Search in texts, answers, creator and suggester names"),
				"sort":   jsEnum("Sort (default status)", "status", "created", "creator", "type", "plays", "accuracy", "skips"),
				"dir":    jsEnum("Sort direction", "asc", "desc"),
				"offset": offset, "limit": limit})},
		{Name: "list_company_questions", Edition: store.EditionCompany, Title: "List company questions", ReadOnly: true, Staff: true,
			run: toolListFamilyQuestions,
			Description: "Moderators/admins: the company questions (staff-written and suggested by players) with paging, " +
				"filter and search. status moderate (default) = open player suggestions and questions still in review; " +
				"active, inactive, deleted, all. Returns {total, counts per status, questions} with resolved answer options " +
				"and the suggester. Decide with moderate_question.",
			Schema: jsObj(map[string]any{
				"status": jsEnum("Status group (default moderate)", "moderate", "active", "inactive", "deleted", "all"),
				"query":  jsStr("Search in texts, answers, creator and suggester names"),
				"sort":   jsEnum("Sort (default status)", "status", "created", "creator", "type", "plays", "accuracy", "skips"),
				"dir":    jsEnum("Sort direction", "asc", "desc"),
				"offset": offset, "limit": limit})},
		{Name: "get_question", Title: "Get question", ReadOnly: true, Staff: true, run: toolGetQuestion,
			CompanyDescription: "Moderators/admins: one question with texts DE/EN, answer options, creator/suggester, " +
				"status and reason, play statistics, the AI review (verdicts and reasons) and the full conversation with the creator.",
			Description: "Moderators/admins: one question with texts DE/EN, answer options, creator/suggester, status and " +
				"reason, the 14+ flag `mature` (family edition), play statistics, the AI review (verdicts and reasons) and the full conversation with the creator.",
			Schema: jsObj(map[string]any{"questionId": jsID("Question id")}, "questionId")},
		{Name: "moderate_question", Title: "Moderate question", Destructive: true, Staff: true, run: toolModerateQuestion,
			CompanyDescription: "Moderators/admins: decide on a question or write to its creator/suggester. approve = " +
				"activate (accepts a suggestion and books its points; optional message to the creator), reject = reject " +
				"with `reason`, deactivate = take an active question offline (optional message), comment = message to " +
				"the creator without a status change (they can answer; read it with get_question)." + confirm,
			CompanySchema: jsObj(map[string]any{
				"questionId": jsID("Question id"),
				"action":     jsEnum("What to do", "approve", "reject", "deactivate", "comment"),
				"reason":     jsStr("reject: why – shown to the creator/suggester (required)"),
				"message":    jsStr("approve/deactivate: optional note to the creator; comment: the message (required)"),
			}, "questionId", "action"),
			Description: "Moderators/admins: decide on a question or write to its creator/suggester. approve = activate " +
				"(accepts a suggestion and books its points; optional message to the creator), reject = reject with " +
				"`reason`, deactivate = take an active question offline (optional message), comment = message to the " +
				"creator without a status change (they can answer; read it with get_question), set_mature = only change " +
				"the 14+ flag. `mature` (family edition) marks a question as only for players aged 14+ (\"E\"; hidden from " +
				"younger players) and can be combined with any action." + confirm,
			Schema: jsObj(map[string]any{
				"questionId": jsID("Question id"),
				"action":     jsEnum("What to do", "approve", "reject", "deactivate", "comment", "set_mature"),
				"mature":     jsBool("14+ flag (family edition): true = only for players aged 14+"),
				"reason":     jsStr("reject: why – shown to the creator/suggester (required)"),
				"message":    jsStr("approve/deactivate: optional note to the creator; comment: the message (required)"),
			}, "questionId", "action")},
		{Name: "list_reports", Title: "List reports", ReadOnly: true, Staff: true, run: toolListReports,
			Description: "Moderators/admins: player reports about wrong questions or facts, grouped by question (key, " +
				"question text DE/EN, kind personalized/company/auto/special, whether it is offline) with each report's " +
				"id, reporter, reason, comment, status, conversation summary and `asked`: the question exactly as the reporter " +
				"saw it (text, hasImage, answer options with correct/chosen, result correct/wrong/skipped/expired; null once " +
				"the served instance is gone), lostPoints (what the answer cost the reporter – refunded if the report is " +
				"justified; lostEstimated = estimate for reports from before this was recorded) and, once rewarded, " +
				"rewardPoints (total credited) / rewardRefund (the refund part; the rest is the finder's fee). status " +
				"open (default) or resolved.",
			Schema: jsObj(map[string]any{
				"status": jsEnum("open (default) or resolved", "open", "resolved"),
				"limit":  jsInt("Maximum number of questions (default 30)", 1, 200)})},
		{Name: "get_report", Title: "Get report", ReadOnly: true, Staff: true, run: toolGetReport,
			Description: "Moderators/admins: one report with its question (all reports on it), what the reporter was asked " +
				"(`asked`: options, correct/chosen, result) and the conversation with the reporter (marks the reporter's " +
				"messages as read).",
			Schema: jsObj(map[string]any{"reportId": jsID("Report id from list_reports")}, "reportId")},
		{Name: "handle_report", Title: "Handle report", Destructive: true, Staff: true, run: toolHandleReport,
			Description: "Moderators/admins: reply = message to the reporter (reportId + message); dismiss = the question " +
				"is fine, all open reports on it are closed and a question the reports took offline comes back; confirm = " +
				"the report is right, the question stays/goes offline (for personal questions the creator is told). " +
				"dismiss/confirm act on the whole question (reportId or key) and can send `message` to that reporter " +
				"first. justified: the reporters were right → every open report on the question gets its lost points " +
				"back + a 250-point finder's fee (each once; the reporter sees a note in the report conversation). " +
				"Without justified nothing is credited (also on confirm); a report caused by a bug that is fixed now → " +
				"dismiss with justified: true (the fixed question stays online). Confirm the decision with the user.",
			Schema: jsObj(map[string]any{
				"action":   jsEnum("What to do", "reply", "dismiss", "confirm"),
				"reportId": jsID("Report id (required for reply and for a message)"),
				"key":      jsStr("Alternatively for dismiss/confirm: the question key from list_reports"),
				"message":  jsStr("Message to the reporter"),
				"justified": jsBool("dismiss/confirm: the report was right → " +
					"refund the reporters' lost points + 250 finder's fee. Default false (close without credit); " +
					"on dismiss when the report was caused by a bug that is fixed now"),
			}, "action")},
		{Name: "family_moderation_queue", Edition: store.EditionFamily, Title: "Family moderation queue", ReadOnly: true, Staff: true, run: toolFamilyModerationQueue,
			Description: "Moderators/admins, family tenants only: view open (default) = new persons and relations entered " +
				"by players, claims (\"I am this person\") and disputed relations, each with type, id and a sentence DE/EN; " +
				"view rejected = earlier rejections with reason (restorable ones can be undone with moderate_family_entry restore).",
			Schema: jsObj(map[string]any{"view": jsEnum("open (default) or rejected", "open", "rejected")})},
		{Name: "moderate_family_entry", Edition: store.EditionFamily, Title: "Moderate family entry", Destructive: true, Staff: true, run: toolModerateFamilyEntry,
			Description: "Moderators/admins, family tenants only: approve = the entry stays (relations become confirmed, a " +
				"dispute is dismissed, a claim counts); reject = delete the entry (person incl. its relations, or relation) " +
				"or unlink the claiming login, the contributor loses its points – `reason` is required and recorded; " +
				"approve_all = approve the given items; restore = undo a rejection (id = rejection id from the rejected " +
				"view). Persons with a login can't be rejected. Confirm rejections with the user.",
			Schema: jsObj(map[string]any{
				"action": jsEnum("What to do", "approve", "reject", "approve_all", "restore"),
				"type":   jsEnum("approve/reject: entry type from the queue", "person", "relation", "claim"),
				"id":     jsID("approve/reject: entry id from the queue; restore: rejection id"),
				"reason": jsStr("reject: why (required, max 500 characters)"),
				"items": map[string]any{"type": "array", "description": "approve_all: the queue entries to approve (max 200)",
					"items": jsObj(map[string]any{"type": jsEnum("Entry type", "person", "relation", "claim"), "id": jsID("Entry id")}, "type", "id")},
			}, "action")},
		{Name: "delete_question", Title: "Delete question", Destructive: true, Staff: true, run: toolDeleteQuestion,
			CompanyDescription: "Moderators/admins: soft-delete a question (own player questions, company questions and " +
				"suggestions) – it is no longer played and disappears from the creator's lists; restorable with " +
				"restore_question for 30 days (purgeAt), then purged for good. Confirm with the user first.",
			Description: "Moderators/admins: soft-delete a question (own player questions, family/company questions and " +
				"suggestions) – it is no longer played and disappears from the creator's lists; restorable with " +
				"restore_question for 30 days (purgeAt), then purged for good. Confirm with the user first.",
			Schema: jsObj(map[string]any{"questionId": jsID("Question id")}, "questionId")},
		{Name: "restore_question", Title: "Restore deleted question", Staff: true, run: toolRestoreQuestion,
			CompanyDescription: "Moderators/admins: restore a question deleted with delete_question (within 30 days). It " +
				"comes back deactivated – activate it with moderate_question approve.",
			Description: "Moderators/admins: restore a question deleted with delete_question (within 30 days). It comes " +
				"back deactivated (converted family questions: converted) – activate it with moderate_question approve.",
			Schema: jsObj(map[string]any{"questionId": jsID("Question id")}, "questionId")},
		{Name: "list_converted_family_questions", Edition: store.EditionFamily, Title: "List converted family questions", ReadOnly: true, Staff: true,
			run: toolListConvertedFamilyQuestions,
			Description: "Moderators/admins, family tenants only: family questions staff converted into an own player " +
				"question (status converted) with id (= old family question id), texts DE/EN, answerType, the derived " +
				"question (derivedQuestionId, derivedCategory personal/other/general, derivedStatus, owner) and " +
				"matchesNewRules (false = converted by the old rules, which always made one person the correct answer and " +
				"dropped the original answers – repair with preview_reconvert_family_question + reconvert_family_question; " +
				"problem = why it can't be re-converted).",
			Schema: jsObj(map[string]any{})},
		{Name: "preview_reconvert_family_question", Edition: store.EditionFamily, Title: "Preview re-conversion", ReadOnly: true, Staff: true,
			run: toolPreviewReconvert,
			Description: "Moderators/admins, family tenants only: what reconvert_family_question would change – the derived " +
				"question recomputed with the current rules (category, target person/freetext, owner, texts, answers with " +
				"the correct one marked, subject) next to its current category; unchanged = already correct. Writes nothing.",
			Schema: jsObj(map[string]any{"questionId": jsID("The converted family question (id from list_converted_family_questions)")}, "questionId")},
		{Name: "reconvert_family_question", Edition: store.EditionFamily, Title: "Re-convert family question", Destructive: true, Staff: true,
			run: toolReconvert,
			Description: "Moderators/admins, family tenants only: repair the own question a family question was converted " +
				"into – updated in place with the current rules (original answers and correct answer kept: person answers → " +
				"personal/about someone else, text answers → about someone else as a question about the person when the " +
				"derived question has a subject other than the owner, else general). Id, owner, texts, image and statistics " +
				"stay, no credits, no message to the owner; a new subject is asked to accept/reject. Idempotent " +
				"(unchanged = nothing to do). Show the preview to the user and confirm first.",
			Schema: jsObj(map[string]any{"questionId": jsID("The converted family question (id from list_converted_family_questions)")}, "questionId")},
		{Name: "merge_persons", Edition: store.EditionFamily, Title: "Merge duplicate persons", Destructive: true, Staff: true, run: toolMergePersons,
			Description: "Admins only (admin mode on), family tenants: merge a duplicate person into another one – all " +
				"relations of `duplicateId` move to `intoId` (duplicate edges are dropped), empty fields of `intoId` are filled " +
				"from the duplicate (its own values win), a login and photo are taken over, then the duplicate is deleted. " +
				"Check both with get_person first and confirm with the user which one stays.",
			Schema: jsObj(map[string]any{
				"duplicateId": jsID("The duplicate person (deleted afterwards)"),
				"intoId":      jsID("The person that stays"),
			}, "duplicateId", "intoId")},
	}
}

func toolMergePersons(m *mcpSession, args json.RawMessage) (any, error) {
	var raw map[string]json.RawMessage
	if err := parseArgs(args, &raw); err != nil {
		return nil, err
	}
	dup, err := needID(raw, "duplicateId")
	if err != nil {
		return nil, err
	}
	into, err := needID(raw, "intoId")
	if err != nil {
		return nil, err
	}
	if dup == into {
		return nil, errors.New("invalid arguments: duplicateId and intoId must differ")
	}
	if !m.t.IsFamily() {
		return nil, errNoFamilyQueue
	}
	var out map[string]any
	err = m.call("POST", "/api/admin/family/persons/"+dup.String()+"/merge", map[string]any{"into": into}, &out)
	return out, err
}

// flexBool: a boolean that also accepts "true"/"false" strings – MCP clients with a stale tool schema send unknown
// parameters as strings.
type flexBool bool

func (b *flexBool) UnmarshalJSON(data []byte) error {
	switch strings.Trim(strings.ToLower(string(data)), `" `) {
	case "true", "1", "yes":
		*b = true
	case "false", "0", "no", "", "null":
		*b = false
	default:
		return fmt.Errorf("invalid boolean %s", data)
	}
	return nil
}

// ---- converted family questions (repair of old conversions) ----

var errNoConverted = errors.New("converted family questions exist only in family edition tenants")

func toolListConvertedFamilyQuestions(m *mcpSession, _ json.RawMessage) (any, error) {
	if !m.t.IsFamily() {
		return nil, errNoConverted
	}
	var out map[string]any
	err := m.call("GET", "/api/admin/company-questions/converted", nil, &out)
	return out, err
}

func toolPreviewReconvert(m *mcpSession, args json.RawMessage) (any, error) {
	return reconvertTool(m, args, true)
}

func toolDeleteQuestion(m *mcpSession, args json.RawMessage) (any, error) {
	return questionDeletedTool(m, args, "DELETE", "")
}

func toolRestoreQuestion(m *mcpSession, args json.RawMessage) (any, error) {
	return questionDeletedTool(m, args, "POST", "/restore")
}

// questionDeletedTool: soft delete / restore through the admin endpoints (api/admin_handlers.go).
func questionDeletedTool(m *mcpSession, args json.RawMessage, method, suffix string) (any, error) {
	var raw map[string]json.RawMessage
	if err := parseArgs(args, &raw); err != nil {
		return nil, err
	}
	id, err := needID(raw, "questionId")
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := m.call(method, "/api/admin/questions/"+id.String()+suffix, nil, &out); err != nil {
		return nil, err
	}
	out["questionId"] = id
	if suffix != "" {
		delete(out, "purgeAt") // restored: nothing will be purged
	}
	return out, nil
}

func toolReconvert(m *mcpSession, args json.RawMessage) (any, error) {
	return reconvertTool(m, args, false)
}

func reconvertTool(m *mcpSession, args json.RawMessage, preview bool) (any, error) {
	var raw map[string]json.RawMessage
	if err := parseArgs(args, &raw); err != nil {
		return nil, err
	}
	id, err := needID(raw, "questionId")
	if err != nil {
		return nil, err
	}
	if !m.t.IsFamily() {
		return nil, errNoConverted
	}
	var out map[string]any
	if err := m.call("POST", "/api/admin/company-questions/"+id.String()+"/reconvert", map[string]any{"preview": preview}, &out); err != nil {
		return nil, err
	}
	if answers, ok := out["answers"].([]any); ok { // no storage keys for the assistant
		for _, a := range answers {
			if am, ok := a.(map[string]any); ok {
				if v, ok := am["media"]; ok {
					delete(am, "media")
					am["hasImage"] = v != nil && v != ""
				}
				if v, ok := am["photo"]; ok {
					delete(am, "photo")
					am["hasPhoto"] = v != nil && v != ""
				}
			}
		}
	}
	return out, nil
}
