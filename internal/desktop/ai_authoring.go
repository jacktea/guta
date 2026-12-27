package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jacktea/guta/internal/agent"
)

// AiAuthoringRuntime is optionally implemented by EditorRuntime to push
// streaming inline AI authoring events and trigger the full-document AI modal
// inside the reused WebView.
type AiAuthoringRuntime interface {
	EmitAiAuthoringEvent(ctx context.Context, ev agent.AuthoringEvent) error
	OpenDocumentAiModal(ctx context.Context, action string) error
}

// EmitAiAuthoringEvent dispatches one streaming event to
// window.__gutaAiAuthoring.dispatch(ev) inside the reused WebView.
func (r *PageEditorRuntime) EmitAiAuthoringEvent(ctx context.Context, ev agent.AuthoringEvent) error {
	payload, err := json.Marshal(ev)
	if err != nil {
		return fmt.Errorf("desktop: encode ai authoring event: %w", err)
	}
	_, err = r.eval(ctx, fmt.Sprintf(`
const api = window.__gutaAiAuthoring;
if (!api || typeof api.dispatch !== "function") return false;
api.dispatch(%s);
return true;
`, payload))
	if err != nil {
		return fmt.Errorf("desktop: emit ai authoring event: %w", err)
	}
	return nil
}

// OpenDocumentAiModal opens the in-WebView full-document AI modal with the
// requested initial action (e.g. "rewrite", "polish", "structurize").
func (r *PageEditorRuntime) OpenDocumentAiModal(ctx context.Context, action string) error {
	actJSON, err := json.Marshal(action)
	if err != nil {
		return fmt.Errorf("desktop: encode ai action: %w", err)
	}
	_, err = r.eval(ctx, fmt.Sprintf(`
const api = window.__gutaAiAuthoring;
if (!api || typeof api.openDocumentAi !== "function") return false;
return api.openDocumentAi(%s);
`, actJSON))
	if err != nil {
		return fmt.Errorf("desktop: open document ai modal: %w", err)
	}
	return nil
}

// StartAiAuthoring executes a direct streaming AI authoring request using the
// active BYOK provider and pushes incremental events to the WebView.
func (st *ShellState) StartAiAuthoring(ctx context.Context, req agent.AuthoringRequest) (agent.AuthoringResult, error) {
	if st == nil {
		return agent.AuthoringResult{}, errors.New("desktop: missing shell state")
	}
	svc, err := st.ensureAIService()
	if err != nil {
		return agent.AuthoringResult{}, err
	}
	if req.DocID == "" {
		req.DocID = st.activeDocIDForAI()
	}
	var emitter AiAuthoringRuntime
	if rt, ok := st.EditorRuntime().(AiAuthoringRuntime); ok {
		emitter = rt
	}
	return svc.Authoring(ctx, req, func(ev agent.AuthoringEvent) {
		if emitter != nil {
			_ = emitter.EmitAiAuthoringEvent(ctx, ev)
		}
	})
}

// CancelAiAuthoring aborts an in-flight inline/full-document AI authoring stream.
func (st *ShellState) CancelAiAuthoring(streamID string) {
	if st == nil {
		return
	}
	if svc, err := st.ensureAIService(); err == nil {
		svc.CancelAuthoring(streamID)
	}
}

// OpenDocumentAiFromUI asks the WebView to open the full-document AI modal for
// the given action (triggered from the document's "..." More menu).
func (st *ShellState) OpenDocumentAiFromUI(action string) {
	if st == nil {
		return
	}
	rt, ok := st.EditorRuntime().(AiAuthoringRuntime)
	if !ok || rt == nil {
		return
	}
	go func() {
		if err := rt.OpenDocumentAiModal(context.Background(), action); err != nil {
			st.setStatusError(err)
		}
	}()
}

// --- HostBridge bindings ---

// StartAiAuthoring runs one direct streaming inline/full-document AI request.
func (b *HostBridge) StartAiAuthoring(ctx context.Context, req agent.AuthoringRequest) (agent.AuthoringResult, error) {
	if b == nil || b.state == nil {
		return agent.AuthoringResult{}, errors.New("desktop: missing shell state")
	}
	return b.state.StartAiAuthoring(ctx, req)
}

// CancelAiAuthoring aborts an in-flight inline/full-document AI request.
func (b *HostBridge) CancelAiAuthoring(_ context.Context, streamID string) error {
	if b == nil || b.state == nil {
		return errors.New("desktop: missing shell state")
	}
	b.state.CancelAiAuthoring(streamID)
	return nil
}
