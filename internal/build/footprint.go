package build

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"tealprint/internal/docs"
	"tealprint/internal/graph"
)

// 足跡 (spec 36): what happened to a construction, in the project, so whoever takes
// the project over has it: the proposal, the questions and answers, what the AI
// decided, and how it was verified. Snapshots, works and steps stay in tig; this only
// names them. One file per construction, written when a decision on it is made, so
// nothing lands in the project while it is still a candidate.

// FootprintVersion is the version of the file's format.
const FootprintVersion = 1

// scrubbed replaces what looks like a secret.
const scrubbed = "〔已過濾〕"

var secretKey = regexp.MustCompile(`(?i)(api[_-]?key|secret|password|passwd|token|credential|authorization)`)

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?(-----END [A-Z ]*PRIVATE KEY-----|$)`),
	regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{16,}`),
	regexp.MustCompile(`\b(ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}`),
	regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{16,}`),
	regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{10,}`),
	regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
	regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{30,}`),
	regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`),
	regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]{16,}`),
}

// A value after a name that says it is secret: API_KEY=abc, "token": "abc".
var secretAssignment = regexp.MustCompile(`(?i)((?:api[_-]?key|secret|password|passwd|token|credential)[A-Za-z0-9_-]*["']?\s*[:=]\s*["']?)([^\s"',;&]{6,})`)

// ScrubSecrets takes what looks like a key or a token out of text.
func ScrubSecrets(s string) string {
	for _, re := range secretPatterns {
		s = re.ReplaceAllString(s, scrubbed)
	}
	return secretAssignment.ReplaceAllString(s, "${1}"+scrubbed)
}

// scrubValue goes through a JSON value: a field named like a secret loses its value,
// and every string has what looks like a secret taken out.
func scrubValue(v any) any {
	switch x := v.(type) {
	case string:
		return ScrubSecrets(x)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = scrubValue(e)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			if _, isText := e.(string); isText && secretKey.MatchString(k) {
				out[k] = scrubbed
				continue
			}
			out[k] = scrubValue(e)
		}
		return out
	}
	return v
}

// FootprintPath is where a construction's footprint is, from the project's root.
func FootprintPath(csID string) string { return docs.FootprintDir + "/" + csID + ".json" }

// WriteFootprint writes what happened to a construction. It is a record: when it
// cannot be written that is logged, and the decision it records still stands.
func WriteFootprint(ctx context.Context, p Project, csID string) {
	cs, err := changeSet(p.Engine, csID)
	if err != nil {
		log.Printf("足跡 %s：%v", csID, err)
		return
	}
	raw, err := json.Marshal(footprintOf(ctx, p, cs))
	if err != nil {
		log.Printf("足跡 %s：%v", csID, err)
		return
	}
	var clean any
	if err := json.Unmarshal(raw, &clean); err != nil {
		log.Printf("足跡 %s：%v", csID, err)
		return
	}
	data, err := json.MarshalIndent(scrubValue(clean), "", "  ")
	if err != nil {
		log.Printf("足跡 %s：%v", csID, err)
		return
	}
	file := filepath.Join(p.Root, filepath.FromSlash(FootprintPath(csID)))
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		log.Printf("足跡 %s：%v", csID, err)
		return
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		log.Printf("足跡 %s：%v", csID, err)
		return
	}
	if err := os.Rename(tmp, file); err != nil {
		os.Remove(tmp)
		log.Printf("足跡 %s：%v", csID, err)
	}
}

// footprintOf picks what the file says. It is named field by field, so something new
// on a construction does not end up in the project without anyone deciding it should.
func footprintOf(ctx context.Context, p Project, cs *graph.Node) map[string]any {
	a := cs.Attrs
	result, _ := a["result"].(map[string]any)
	out := map[string]any{
		"version": FootprintVersion, "id": cs.ID, "goal": a["goal"], "status": a["status"], "by": cs.Actor,
		"proposal": map[string]any{
			"risk": a["risk"], "degree": a["degree"], "major": a["major"], "scope": a["scope"],
			"newSentences": a["newSentences"], "pins": a["pins"], "base": a["base"],
			"doneWhen": a["doneWhen"], "verifyHow": a["verifyHow"], "checks": a["checks"], "warnings": a["warnings"],
		},
		"construction": map[string]any{
			"builder": a["builderActor"], "startedAt": a["startedAt"], "finishedAt": a["finishedAt"],
			"ground": a["snapshot"], "tree": a["tigAfter"], "files": result["changedFiles"], "commits": result["commits"],
			// Its own words, kept as that: the review does not read them.
			"builderSaid": result["summary"],
		},
		"decision": map[string]any{"merged": a["merged"] == true, "discarded": a["discarded"] == true, "note": a["notice"]},
	}
	if request, ok := p.Engine.Projection().Detail(str(a["request"])); ok {
		out["request"] = request.Node.Attrs["text"]
	}

	questions := []map[string]any{}
	verifications := []map[string]any{}
	p.Engine.Projection().Read(func(g *graph.Graph, _ int64) {
		for _, n := range g.Nodes() {
			if n.Attrs["changeSet"] != cs.ID {
				continue
			}
			switch n.Type {
			case "Question":
				questions = append(questions, map[string]any{
					"kind": n.Attrs["kind"], "text": n.Attrs["text"], "options": n.Attrs["options"],
					"status": n.Attrs["status"], "answer": n.Attrs["answer"],
				})
			case "Verification":
				verifications = append(verifications, map[string]any{
					"title": n.Attrs["title"], "command": n.Attrs["command"], "where": n.Attrs["where"],
				})
			}
		}
	})
	out["questions"] = questions
	out["verification"] = map[string]any{"review": a["review"], "items": verifications}

	decisions := []DecisionRecord{}
	if all, err := ReadDecisions(ctx, p.Engine.Log()); err == nil {
		for _, d := range all {
			if strings.EqualFold(d.ChangeSet, cs.ID) {
				decisions = append(decisions, d)
			}
		}
	}
	out["aiDecisions"] = decisions
	return out
}
