package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/jacktea/gota/internal/vault"
)

// PDFAnnotationMergeConflict describes one annotation or comment whose local
// and remote versions changed at the same logical timestamp and therefore need
// an explicit per-item decision.
type PDFAnnotationMergeConflict struct {
	Kind               string              `json:"kind"`
	ID                 string              `json:"id"`
	TargetAnnotationID string              `json:"target_annotation_id,omitempty"`
	PageIndex          int                 `json:"page_index,omitempty"`
	Local              map[string]any      `json:"local,omitempty"`
	Remote             map[string]any      `json:"remote,omitempty"`
	LocalUpdatedAt     float64             `json:"local_updated_at,omitempty"`
	RemoteUpdatedAt    float64             `json:"remote_updated_at,omitempty"`
	DefaultChoice      ConflictFieldChoice `json:"default_choice,omitempty"`
}

// PDFAnnotationsMergeDetail exposes the structured result of merging two PDF
// annotations sidecars by annotation/comment ID and updatedAt.
type PDFAnnotationsMergeDetail struct {
	AutoMerged  bool                         `json:"auto_merged"`
	LocalCount  int                          `json:"local_count"`
	RemoteCount int                          `json:"remote_count"`
	MergedCount int                          `json:"merged_count"`
	Conflicts   []PDFAnnotationMergeConflict `json:"conflicts,omitempty"`
	Merged      map[string]any               `json:"merged,omitempty"`
}

// DecodePDFAnnotations parses a PdfData JSON sidecar into a normalized map.
func DecodePDFAnnotations(raw []byte) (map[string]any, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return normalizePDFDataMap(nil), nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("app: decode pdf annotations: %w", err)
	}
	return normalizePDFDataMap(m), nil
}

// MergePDFAnnotationsJSON merges local and remote PdfData sidecars by
// annotation/comment ID and updatedAt, applying optional per-item choices.
func MergePDFAnnotationsJSON(localRaw, remoteRaw []byte, choices map[string]ConflictFieldChoice) (map[string]any, *PDFAnnotationsMergeDetail, error) {
	local, err := DecodePDFAnnotations(localRaw)
	if err != nil {
		return nil, nil, err
	}
	remote, err := DecodePDFAnnotations(remoteRaw)
	if err != nil {
		return nil, nil, err
	}
	merged, detail := MergePDFAnnotationsData(local, remote, choices)
	return merged, detail, nil
}

// MergePDFAnnotationsData merges two normalized PdfData maps.
func MergePDFAnnotationsData(local, remote map[string]any, choices map[string]ConflictFieldChoice) (map[string]any, *PDFAnnotationsMergeDetail) {
	local = normalizePDFDataMap(local)
	remote = normalizePDFDataMap(remote)
	conflicts := make([]PDFAnnotationMergeConflict, 0)
	localAnns := pdfMapSlice(local["annotations"])
	remoteAnns := pdfMapSlice(remote["annotations"])
	localByID := make(map[string]map[string]any, len(localAnns))
	remoteByID := make(map[string]map[string]any, len(remoteAnns))
	localOrder := make([]string, 0, len(localAnns))
	remoteOrder := make([]string, 0, len(remoteAnns))
	for i, ann := range localAnns {
		key := pdfAnnotationKey(ann, i)
		localByID[key] = ann
		localOrder = append(localOrder, key)
	}
	for i, ann := range remoteAnns {
		key := pdfAnnotationKey(ann, i)
		remoteByID[key] = ann
		remoteOrder = append(remoteOrder, key)
	}
	seen := make(map[string]bool, len(localAnns))
	mergedAnns := make([]any, 0, len(localAnns)+len(remoteAnns))
	for _, key := range localOrder {
		lAnn := localByID[key]
		seen[key] = true
		rAnn, ok := remoteByID[key]
		if !ok {
			mergedAnns = append(mergedAnns, clonePDFMap(lAnn))
			continue
		}
		merged := mergePDFAnnotationPair(lAnn, rAnn, key, choices, &conflicts)
		mergedAnns = append(mergedAnns, merged)
	}
	for _, key := range remoteOrder {
		if seen[key] {
			continue
		}
		mergedAnns = append(mergedAnns, clonePDFMap(remoteByID[key]))
	}

	merged := map[string]any{
		"version":     firstPDFString(local["version"], remote["version"], "1.0"),
		"annotations": mergedAnns,
	}
	if meta := firstPDFMap(local["meta"], remote["meta"]); meta != nil {
		merged["meta"] = clonePDFMap(meta)
	}
	if wm := firstPDFValue(local["watermark"], remote["watermark"]); wm != nil {
		merged["watermark"] = clonePDFAny(wm)
	}
	if templates := firstPDFArray(local["templates"], remote["templates"]); templates != nil {
		merged["templates"] = templates
	} else {
		merged["templates"] = []any{}
	}
	detail := &PDFAnnotationsMergeDetail{
		AutoMerged:  len(conflicts) == 0,
		LocalCount:  len(localAnns),
		RemoteCount: len(remoteAnns),
		MergedCount: len(mergedAnns),
		Conflicts:   conflicts,
		Merged:      merged,
	}
	return merged, detail
}

func mergePDFAnnotationPair(localAnn, remoteAnn map[string]any, key string, choices map[string]ConflictFieldChoice, conflicts *[]PDFAnnotationMergeConflict) map[string]any {
	lClone := clonePDFMap(localAnn)
	rClone := clonePDFMap(remoteAnn)
	id := firstPDFString(localAnn["id"], remoteAnn["id"], key)
	lCore := withoutCommentThread(lClone)
	rCore := withoutCommentThread(rClone)
	lTime := pdfAnnotationUpdatedAt(localAnn)
	rTime := pdfAnnotationUpdatedAt(remoteAnn)
	choice := pdfChoiceFor(choices, "annotation", id)
	var base map[string]any
	switch {
	case reflect.DeepEqual(lCore, rCore):
		base = lClone
	case choice == ChoiceRemote:
		base = rClone
	case choice == ChoiceLocal:
		base = lClone
	case rTime > lTime:
		base = rClone
	case lTime > rTime:
		base = lClone
	default:
		base = lClone
		*conflicts = append(*conflicts, PDFAnnotationMergeConflict{
			Kind:            "annotation",
			ID:              id,
			PageIndex:       pdfInt(localAnn["pageIndex"]),
			Local:           clonePDFMap(localAnn),
			Remote:          clonePDFMap(remoteAnn),
			LocalUpdatedAt:  lTime,
			RemoteUpdatedAt: rTime,
			DefaultChoice:   ChoiceLocal,
		})
	}
	lThread, _ := localAnn["commentThread"].(map[string]any)
	rThread, _ := remoteAnn["commentThread"].(map[string]any)
	lComments := pdfMapSlice(mapGet(lThread, "comments"))
	rComments := pdfMapSlice(mapGet(rThread, "comments"))
	mergedComments, hadComments := mergePDFComments(lComments, rComments, id, choices, conflicts)
	if hadComments || len(mergedComments) > 0 {
		thread := clonePDFMap(firstPDFMap(lThread, rThread, map[string]any{}))
		if len(thread) == 0 {
			thread = map[string]any{}
		}
		threadID := firstPDFString(mapGet(lThread, "id"), mapGet(rThread, "id"), id)
		thread["id"] = threadID
		thread["targetAnnotationId"] = firstPDFString(mapGet(lThread, "targetAnnotationId"), mapGet(rThread, "targetAnnotationId"), id)
		thread["comments"] = mergedComments
		base["commentThread"] = thread
	} else {
		delete(base, "commentThread")
	}
	return base
}

func mergePDFComments(localComments, remoteComments []map[string]any, annotationID string, choices map[string]ConflictFieldChoice, conflicts *[]PDFAnnotationMergeConflict) ([]any, bool) {
	had := len(localComments) > 0 || len(remoteComments) > 0
	localByID := make(map[string]map[string]any, len(localComments))
	remoteByID := make(map[string]map[string]any, len(remoteComments))
	localOrder := make([]string, 0, len(localComments))
	remoteOrder := make([]string, 0, len(remoteComments))
	for i, c := range localComments {
		key := pdfCommentKey(c, i)
		localByID[key] = c
		localOrder = append(localOrder, key)
	}
	for i, c := range remoteComments {
		key := pdfCommentKey(c, i)
		remoteByID[key] = c
		remoteOrder = append(remoteOrder, key)
	}
	seen := make(map[string]bool, len(localComments))
	out := make([]any, 0, len(localComments)+len(remoteComments))
	for _, key := range localOrder {
		lComment := localByID[key]
		seen[key] = true
		rComment, ok := remoteByID[key]
		if !ok {
			out = append(out, clonePDFMap(lComment))
			continue
		}
		id := firstPDFString(lComment["id"], rComment["id"], key)
		if reflect.DeepEqual(lComment, rComment) {
			out = append(out, clonePDFMap(lComment))
			continue
		}
		lTime := pdfCommentUpdatedAt(lComment)
		rTime := pdfCommentUpdatedAt(rComment)
		choice := pdfChoiceFor(choices, "comment", id)
		switch {
		case choice == ChoiceRemote:
			out = append(out, clonePDFMap(rComment))
		case choice == ChoiceLocal:
			out = append(out, clonePDFMap(lComment))
		case rTime > lTime:
			out = append(out, clonePDFMap(rComment))
		case lTime > rTime:
			out = append(out, clonePDFMap(lComment))
		default:
			out = append(out, clonePDFMap(lComment))
			*conflicts = append(*conflicts, PDFAnnotationMergeConflict{
				Kind:               "comment",
				ID:                 id,
				TargetAnnotationID: annotationID,
				Local:              clonePDFMap(lComment),
				Remote:             clonePDFMap(rComment),
				LocalUpdatedAt:     lTime,
				RemoteUpdatedAt:    rTime,
				DefaultChoice:      ChoiceLocal,
			})
		}
	}
	for _, key := range remoteOrder {
		if seen[key] {
			continue
		}
		out = append(out, clonePDFMap(remoteByID[key]))
	}
	return out, had
}

func pdfChoiceFor(choices map[string]ConflictFieldChoice, kind, id string) ConflictFieldChoice {
	if len(choices) == 0 {
		return ""
	}
	if c, ok := choices[kind+":"+id]; ok && (c == ChoiceLocal || c == ChoiceRemote) {
		return c
	}
	if c, ok := choices[id]; ok && (c == ChoiceLocal || c == ChoiceRemote) {
		return c
	}
	return ""
}

func normalizePDFDataMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in)+2)
	for k, v := range in {
		out[k] = v
	}
	if _, ok := out["version"]; !ok || out["version"] == nil || out["version"] == "" {
		out["version"] = "1.0"
	}
	if _, ok := out["annotations"]; !ok || out["annotations"] == nil {
		out["annotations"] = []any{}
	}
	return out
}

func clonePDFMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	raw, err := json.Marshal(in)
	if err != nil {
		out := make(map[string]any, len(in))
		for k, v := range in {
			out[k] = v
		}
		return out
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return map[string]any{}
	}
	return out
}

func clonePDFAny(v any) any {
	raw, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		return v
	}
	return out
}

func withoutCommentThread(ann map[string]any) map[string]any {
	out := make(map[string]any, len(ann))
	for k, v := range ann {
		if k == "commentThread" {
			continue
		}
		out[k] = v
	}
	return out
}

func pdfMapSlice(v any) []map[string]any {
	items, ok := v.([]any)
	if !ok {
		if maps, ok := v.([]map[string]any); ok {
			return maps
		}
		return nil
	}
	out := make([]map[string]any, 0, len(items))
	for _, raw := range items {
		if m, ok := raw.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func pdfAnnotationKey(ann map[string]any, index int) string {
	if id := pdfIDKey(ann["id"]); id != "" {
		return id
	}
	return fmt.Sprintf("__ann_%d", index)
}

func pdfCommentKey(comment map[string]any, index int) string {
	if id := pdfIDKey(comment["id"]); id != "" {
		return id
	}
	return fmt.Sprintf("__comment_%d", index)
}

func pdfIDKey(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case json.Number:
		return x.String()
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(x), 'f', -1, 32)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	default:
		raw, err := json.Marshal(x)
		if err != nil {
			return fmt.Sprint(x)
		}
		return string(raw)
	}
}

func pdfAnnotationUpdatedAt(ann map[string]any) float64 {
	if meta, ok := ann["metadata"].(map[string]any); ok {
		if t := pdfFloat(meta["updatedAt"]); t != 0 {
			return t
		}
		if t := pdfFloat(meta["createdAt"]); t != 0 {
			return t
		}
	}
	if t := pdfFloat(ann["updatedAt"]); t != 0 {
		return t
	}
	return pdfFloat(ann["createdAt"])
}

func pdfCommentUpdatedAt(comment map[string]any) float64 {
	if t := pdfFloat(comment["updatedAt"]); t != 0 {
		return t
	}
	return pdfFloat(comment["createdAt"])
}

func pdfFloat(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case float32:
		return float64(x)
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case json.Number:
		f, _ := x.Float64()
		return f
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f
	}
	return 0
}

func pdfInt(v any) int {
	return int(pdfFloat(v))
}

func firstPDFString(values ...any) string {
	for _, v := range values {
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			return s
		}
	}
	// Allow a plain fallback string even when signature expects any.
	return ""
}

func firstPDFMap(values ...any) map[string]any {
	for _, v := range values {
		if m, ok := v.(map[string]any); ok && m != nil {
			return m
		}
	}
	return nil
}

func firstPDFValue(values ...any) any {
	for _, v := range values {
		if v != nil {
			return v
		}
	}
	return nil
}

func firstPDFArray(values ...any) []any {
	for _, v := range values {
		if arr, ok := v.([]any); ok {
			return arr
		}
	}
	return nil
}

func mapGet(m map[string]any, key string) any {
	if m == nil {
		return nil
	}
	return m[key]
}

func resolvePDFAnnotationsMerge(ctx context.Context, v *vault.Vault, detail *ConflictDetail, req ConflictResolveRequest) (vault.ObjectRef, error) {
	var merged map[string]any
	var err error
	if len(req.PDFAnnotations) > 0 {
		merged = normalizePDFDataMap(clonePDFMap(req.PDFAnnotations))
	} else {
		var localRaw, remoteRaw []byte
		if detail.Local != nil {
			localRaw = readNodeAnnotationBytes(ctx, v, detail.Local)
		}
		if detail.Remote != nil {
			remoteRaw = readNodeAnnotationBytes(ctx, v, detail.Remote)
		}
		merged, _, err = MergePDFAnnotationsJSON(localRaw, remoteRaw, req.AnnotationChoices)
		if err != nil {
			return vault.ObjectRef{}, err
		}
	}
	raw, err := json.Marshal(merged)
	if err != nil {
		return vault.ObjectRef{}, fmt.Errorf("app: encode merged pdf annotations: %w", err)
	}
	rec, err := v.StoreBlobObject(ctx, "annotations.json", "application/json", raw)
	if err != nil {
		return vault.ObjectRef{}, err
	}
	return vault.ObjectRef{
		ObjectID: rec.SHA256,
		Filename: "annotations.json",
		MimeType: rec.MediaType,
		ByteSize: rec.ByteSize,
	}, nil
}
