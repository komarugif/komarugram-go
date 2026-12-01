// SPDX-License-Identifier: Unlicense OR MIT

package widget

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"komarugram/pkg/quickjs"
)

// Validator is Telegram's validator and CSS sanitizer (validator-bundle.js)
// for one widget, in an instance of pkg/quickjs that runs no widget's code:
// the allowlists of elements, attributes, properties and URLs, which turn
// the widget's untrusted ops into the ops a renderer may be given. It keeps
// its own model of the widget's nodes.
//
// A counted cap passed under the strict policy (the bundle's diagnostic
// limit) is fatal: that batch and every later one come back empty, and the
// owner stops the widget with Stopped as the reason. So is the validator
// failing, out of memory or time: it fails closed.
type Validator struct {
	js     *quickjs.Context
	ctx    context.Context
	onDiag func(kind, detail string)

	mu      sync.Mutex
	stopped string
}

// The validator's API, flattened into globals for Call to reach.
const validatorGlue = `globalThis.__v_processOps = (j) => __twValidator.processOps(j);
globalThis.__v_validateQuery = (j) => __twValidator.validateQuery(j);
globalThis.__v_validateListen = (j) => __twValidator.validateListen(j);
globalThis.__v_validatePreventDefault = (j) => __twValidator.validatePreventDefault(j);
globalThis.__v_validateAnim = (j) => __twValidator.validateAnim(j);
globalThis.__v_setTheme = (t) => __twValidator.setTheme(t);
globalThis.__v_rewriteMediaQuery = (q) => __twValidator.rewriteMediaQuery(q);
globalThis.__v_nodeCount = () => __twValidator.nodeCount();
globalThis.__v_markLoaded = () => { __twValidator.markLoaded(); return ''; };
globalThis.__v_create = (t) => { __twValidator.create(t); return ''; };
globalThis.__v_setPolicy = (p) => __twValidator.setPolicy ? __twValidator.setPolicy(p) : '';`

// NewValidator starts a widget's validator for theme ("light" or "dark").
// onDiag gets its diagnostics, on the goroutine of the call that made them.
func (rt *Runtime) NewValidator(ctx context.Context, theme string, strict bool, onDiag func(kind, detail string)) (*Validator, error) {
	if onDiag == nil {
		onDiag = func(string, string) {}
	}
	b := rt.bundles
	if why := b.refusal(); why != "" {
		onDiag("bundle-mismatch", why)
		return nil, errors.New("widget: " + why)
	}
	js, err := rt.validators.NewContext(ctx)
	if err != nil {
		return nil, err
	}
	v := &Validator{js: js, ctx: context.WithoutCancel(ctx), onDiag: onDiag}
	if err := js.Register(ctx, "__diag", v.diag); err != nil {
		js.Close(ctx)
		return nil, err
	}
	js.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := js.EvalBytecode(ctx, b.validatorBytecode, b.validatorSource); err != nil {
		var thrown *quickjs.Error
		if !errors.As(err, &thrown) {
			js.Close(ctx)
			return nil, err
		}
		onDiag("bytecode", "validator-bundle.js: falling back to source — "+thrown.Message)
		if _, err := js.Eval(ctx, "validator-bundle.js", string(b.validatorSource)); err != nil {
			js.Close(ctx)
			return nil, err
		}
	}
	if _, err := js.Eval(ctx, "validator-glue.js", validatorGlue); err != nil {
		js.Close(ctx)
		return nil, err
	}
	if _, err := js.Call(ctx, "__v_create", theme); err != nil {
		js.Close(ctx)
		return nil, err
	}
	js.SetDeadline(time.Time{})
	if strict {
		v.call("__v_setPolicy", "strict")
	}
	if s := v.Stopped(); s != "" {
		js.Close(ctx)
		return nil, errors.New("widget: the validator: " + s)
	}
	return v, nil
}

// Close lets the validator go.
func (v *Validator) Close() { v.js.Close(v.ctx) }

func (v *Validator) diag(_ context.Context, args []string) (quickjs.Value, error) {
	var kind, detail string
	if len(args) > 0 {
		kind = args[0]
	}
	if len(args) > 1 {
		detail = args[1]
	}
	kind, detail = truncate(kind, 64), truncate(detail, 4000)
	if kind == "limit" {
		v.stop(detail)
	}
	v.onDiag(kind, detail)
	return quickjs.Value{}, nil
}

func (v *Validator) stop(reason string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.stopped == "" {
		v.stopped = reason
	}
}

// Stopped is why the widget must stop, once a counted cap was passed under
// strict (the first limit's detail, as "Text limit exceeded: …") or the
// validator failed; "" until then.
func (v *Validator) Stopped() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.stopped
}

// call calls one of the validator's functions; its string, "" for anything
// else. An exception of the validator is reported (validator-error); its
// running out of time or memory, or its engine failing, stops the widget:
// its model of the widget's nodes is not to be trusted after.
func (v *Validator) call(name string, args ...string) string {
	if v.Stopped() != "" {
		return ""
	}
	v.js.SetDeadline(time.Time{})
	r, err := v.js.Call(v.ctx, name, args...)
	if err != nil {
		var thrown *quickjs.Error
		if errors.As(err, &thrown) {
			first, _, _ := strings.Cut(thrown.Message, "\n")
			v.onDiag("validator-error", name+": "+first)
			return ""
		}
		v.stop(fmt.Sprintf("The validator failed (%s): %v", strings.TrimPrefix(name, "__v_"), err))
		return ""
	}
	if r.Kind != quickjs.String {
		return ""
	}
	return r.Text
}

// metered is call, and how long it took: the widget's time, charged to its
// quota.
func (v *Validator) metered(name string, args ...string) (string, time.Duration) {
	started := time.Now()
	out := v.call(name, args...)
	return out, time.Since(started)
}

func orEmptyList(s string) string {
	if s == "" {
		return "[]"
	}
	return s
}

// ProcessOps turns a batch of the widget's ops into the ops a renderer may
// be given: a JSON array, "[]" when nothing survived.
func (v *Validator) ProcessOps(ops string) (string, time.Duration) {
	out, took := v.metered("__v_processOps", ops)
	return orEmptyList(out), took
}

// ValidateQuery is a layout query cleaned, or false when it was refused.
func (v *Validator) ValidateQuery(q string) (string, bool, time.Duration) {
	out, took := v.metered("__v_validateQuery", q)
	return out, out != "", took
}

// ValidateListen is the event types a renderer may forward.
func (v *Validator) ValidateListen(types string) (string, time.Duration) {
	out, took := v.metered("__v_validateListen", types)
	return orEmptyList(out), took
}

// ValidatePreventDefault is the keys of the default actions a renderer may
// cancel.
func (v *Validator) ValidatePreventDefault(keys string) (string, time.Duration) {
	out, took := v.metered("__v_validatePreventDefault", keys)
	return orEmptyList(out), took
}

// ValidateAnim is the script's animations a renderer may run.
func (v *Validator) ValidateAnim(anims string) (string, time.Duration) {
	out, took := v.metered("__v_validateAnim", anims)
	return orEmptyList(out), took
}

// RewriteMediaQuery answers prefers-color-scheme in a query by the chat's
// theme, before a renderer evaluates it.
func (v *Validator) RewriteMediaQuery(q string) (string, time.Duration) {
	return v.metered("__v_rewriteMediaQuery", q)
}

// SetTheme is the ops that restyle the document for theme.
func (v *Validator) SetTheme(theme string) string { return orEmptyList(v.call("__v_setTheme", theme)) }

// MarkLoaded is the loading tasks over: text changes are rate-limited from
// now on.
func (v *Validator) MarkLoaded() { v.call("__v_markLoaded") }

// NodeCount is the nodes of the validator's model of the widget.
func (v *Validator) NodeCount() int {
	if v.Stopped() != "" {
		return 0
	}
	v.js.SetDeadline(time.Time{})
	r, err := v.js.Call(v.ctx, "__v_nodeCount")
	if err != nil || r.Kind != quickjs.Number || r.Num < 0 || r.Num > 1<<30 {
		return 0
	}
	return int(r.Num)
}
