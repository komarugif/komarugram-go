// SPDX-License-Identifier: Unlicense OR MIT

// twlshim is twidget's renderer, TwidgetCore over its fork of litehtml, as a
// WebAssembly reactor for pkg/litehtml: the `twl_*` C ABI of twidget's
// platforms/web/wasm.cpp, written anew for one renderer per instance and a
// host that is not a page. What wasm.cpp asks of JavaScript, the backend's
// fonts, text widths, images and canvases, is asked of the host's imports
// here; what it returns as JSON strings is written to one buffer the host
// reads (twl_out).
//
// What comes in is written by the host into the buffer twl_in gives. A call
// that answers with text answers with its length, and the text is at
// twl_out until the next call; the host trusts neither.
//
// No exceptions (-fno-exceptions) and no threads: the module builds with
// twidget's renderer and litehtml patched against the one exception they
// throw (build.sh), and runs on the caller's thread.
#include "renderer.h"

#include <cmath>
#include <cstdint>
#include <cstdlib>
#include <cstring>
#include <memory>
#include <string>
#include <string_view>
#include <vector>

using twidget::Json;

#define IMPORT(name) __attribute__((import_module("host"), import_name(#name)))
#define EXPORT(name) extern "C" __attribute__((export_name(#name)))

// The backend (core/src/backend.h), one call of the host's for each of its
// functions. Strings go as a pointer and a length; the host writes what it
// answers beside a number into the module's memory, where it is pointed to.

// create_font answers a font's handle, 0 for none, and writes its metrics at
// metrics: ascent, descent, height, x_height, zero_width, em_ascent and
// em_descent, as seven floats.
IMPORT(create_font) int host_create_font(const char* families, uint32_t families_len, float size, int weight, int italic,
                                         const char* features, uint32_t features_len, float* metrics);
IMPORT(delete_font) void host_delete_font(int font);
IMPORT(text_width) float host_text_width(int font, const char* text, uint32_t len);
// load_image answers 1 for an image the host decoded, and writes its width and
// height in CSS px at size as two floats.
IMPORT(load_image) int host_load_image(int id, const char* url, uint32_t len, float* size);
// canvas_run gives canvas id's batch of drawing, as JSON (twlite::to_json).
IMPORT(canvas_run) void host_canvas_run(int id, int w, int h, const char* ops, uint32_t len);
// canvas_read answers 1 and writes w * h * 4 bytes of straight RGBA at rgba,
// or answers 0 without a canvas.
IMPORT(canvas_read) int host_canvas_read(int id, int x, int y, int w, int h, uint8_t* rgba);
IMPORT(canvas_release) void host_canvas_release(int id);

namespace {

class HostBackend : public twlite::Backend {
public:
    int create_font(const std::string& families, float size, int weight, bool italic, const std::string& features, twlite::FontMetrics& out) override {
        float m[7] = {};
        int font = host_create_font(families.data(), uint32_t(families.size()), size, weight, italic ? 1 : 0, features.data(),
                                    uint32_t(features.size()), m);
        out.ascent = m[0];
        out.descent = m[1];
        out.height = m[2];
        out.x_height = m[3];
        out.zero_width = m[4];
        out.em_ascent = m[5];
        out.em_descent = m[6];
        return font;
    }
    void delete_font(int font) override { host_delete_font(font); }
    float text_width(int font, const std::string& text) override { return host_text_width(font, text.data(), uint32_t(text.size())); }
    bool load_image(int id, const std::string& url, float& w, float& h) override {
        float size[2] = {};
        bool known = host_load_image(id, url.data(), uint32_t(url.size()), size) != 0;
        w = size[0];
        h = size[1];
        return known;
    }
    void canvas_run(int id, int w, int h, const std::vector<twlite::CanvasOp>& ops) override {
        std::string json = twlite::to_json(ops);
        host_canvas_run(id, w, h, json.data(), uint32_t(json.size()));
    }
    bool canvas_read(int id, int x, int y, int w, int h, std::vector<uint8_t>& rgba) override {
        if (w <= 0 || h <= 0) {
            rgba.clear();
            return false;
        }
        rgba.assign(size_t(w) * size_t(h) * 4, 0);
        return host_canvas_read(id, x, y, w, h, rgba.data()) != 0;
    }
    void canvas_release(int id) override { host_canvas_release(id); }
};

HostBackend backend;
std::unique_ptr<twlite::Renderer> renderer;

uint8_t* in;
std::string out;

uint32_t answer(std::string text) {
    out = std::move(text);
    return uint32_t(out.size());
}

uint32_t messages(const std::vector<Json>& list) {
    Json arr = Json::array();
    for (const Json& m : list) arr.push(m);
    return answer(arr.dump());
}

std::string_view input(uint32_t at, uint32_t len) { return in ? std::string_view(reinterpret_cast<const char*>(in) + at, len) : std::string_view(); }

} // namespace

// twl_in gives a buffer of n bytes for what the next call reads, in place of
// the one before; of none, it lets the buffer go.
EXPORT(twl_in) uint8_t* twl_in(uint32_t n) {
    std::free(in);
    in = n ? static_cast<uint8_t*>(std::malloc(n)) : nullptr;
    return in;
}

// twl_out is where the text of the last call that answered with one is.
EXPORT(twl_out) const char* twl_out() { return out.data(); }

// twl_create makes the instance's renderer, for a bubble width CSS px wide at
// dpr device pixels to the CSS px, in the dark theme or the light; 0 when it
// has one.
EXPORT(twl_create) int twl_create(double width, double dpr, int dark) {
    if (renderer) return 0;
    renderer = std::make_unique<twlite::Renderer>(width, dpr, dark != 0, backend);
    return 1;
}

// twl_receive takes one host → renderer message of the protocol, the len
// bytes of JSON in the input, and answers the renderer → host messages.
EXPORT(twl_receive) uint32_t twl_receive(uint32_t len) {
    if (!renderer) return answer("[]");
    auto msg = Json::parse(input(0, len));
    if (!msg) return answer("[{\"type\":\"violation\",\"detail\":\"bad message\"}]");
    return messages(renderer->receive(*msg));
}

EXPORT(twl_set_width) uint32_t twl_set_width(double width) {
    std::vector<Json> list;
    if (renderer) renderer->set_width(width, list);
    return messages(list);
}

EXPORT(twl_set_max_height) uint32_t twl_set_max_height(double height) {
    std::vector<Json> list;
    if (renderer) renderer->set_max_height(height, list);
    return messages(list);
}

EXPORT(twl_set_theme) uint32_t twl_set_theme(int dark) {
    std::vector<Json> list;
    if (renderer) renderer->set_theme(dark != 0, list);
    return messages(list);
}

// twl_pointer is a press, a move, a release or a cancel (action 0 to 3) of a
// finger, a pen or (mouse) a mouse; twidget's twl_touch is the same with
// mouse 0.
EXPORT(twl_pointer) uint32_t twl_pointer(int action, double x, double y, int pointer, int primary, int mouse, int modifiers, int button) {
    if (!renderer) return answer("[]");
    return messages(renderer->touch(action, x, y, pointer, primary != 0, mouse != 0, modifiers, button));
}

EXPORT(twl_hover) uint32_t twl_hover(int action, double x, double y, int modifiers) {
    if (!renderer) return answer("[]");
    return messages(renderer->hover(action, x, y, modifiers));
}

EXPORT(twl_wheel) uint32_t twl_wheel(double x, double y, double dx, double dy, int mode, int modifiers) {
    if (!renderer) return answer("[]");
    return messages(renderer->wheel(x, y, dx, dy, mode, modifiers));
}

// twl_key reads the event's type, key and code from the input, of these
// lengths, one after another.
EXPORT(twl_key) uint32_t twl_key(uint32_t type_len, uint32_t key_len, uint32_t code_len, int repeat, int modifiers) {
    if (!renderer) return answer("[]");
    std::string type(input(0, type_len)), key(input(type_len, key_len)), code(input(type_len + key_len, code_len));
    return messages(renderer->key(type, key, code, repeat != 0, modifiers));
}

EXPORT(twl_editor) uint32_t twl_editor() { return answer(renderer ? renderer->editor_json() : "null"); }

// twl_edit reads the text and then the input type from the input, of these
// lengths; an empty input type is insertText.
EXPORT(twl_edit) uint32_t twl_edit(double generation, uint32_t text_len, uint32_t type_len) {
    if (!renderer) return answer("[]");
    std::string text(input(0, text_len)), type(input(text_len, type_len));
    return messages(renderer->edit(uint64_t(generation), text, type.empty() ? "insertText" : type));
}

EXPORT(twl_end_editing) uint32_t twl_end_editing() {
    if (!renderer) return answer("[]");
    return messages(renderer->end_editing());
}

EXPORT(twl_selected_text) uint32_t twl_selected_text() { return answer(renderer ? renderer->selected_text() : std::string()); }

EXPORT(twl_clear_selection) int twl_clear_selection() { return renderer && renderer->clear_selection() ? 1 : 0; }

EXPORT(twl_selectable_text) uint32_t twl_selectable_text() { return answer(renderer ? renderer->selectable_text_json() : "[]"); }

EXPORT(twl_cursor) uint32_t twl_cursor() { return answer(renderer ? renderer->cursor() : "auto"); }

EXPORT(twl_master_css) uint32_t twl_master_css() { return answer(renderer ? renderer->master_css() : std::string()); }

EXPORT(twl_theme_variables) uint32_t twl_theme_variables() { return answer(renderer ? renderer->theme_variables_json() : "{}"); }

EXPORT(twl_set_resize_tracking) void twl_set_resize_tracking(int enabled, int prefers_bottom) {
    if (renderer) renderer->set_resize_tracking(enabled != 0, prefers_bottom != 0);
}

// twl_tick is one display frame: animations advance, coalesced moves go out.
EXPORT(twl_tick) uint32_t twl_tick() {
    if (!renderer) return answer("[]");
    return messages(renderer->tick());
}

EXPORT(twl_wants_tick) int twl_wants_tick() { return renderer && renderer->wants_tick() ? 1 : 0; }

EXPORT(twl_next_tick_in) double twl_next_tick_in() { return renderer ? renderer->next_tick_in() : INFINITY; }

EXPORT(twl_set_compositing) void twl_set_compositing(int enabled) {
    if (renderer) renderer->set_compositing(enabled != 0);
}

EXPORT(twl_composition) uint32_t twl_composition() { return answer(renderer ? twlite::to_json(renderer->composition()) : "{\"v\":0,\"l\":[]}"); }

EXPORT(twl_clock) double twl_clock() { return twlite::Renderer::clock(); }

// twl_layer_content answers layer index of the last composition as a display
// list, and 0xffffffff past the last layer.
EXPORT(twl_layer_content) uint32_t twl_layer_content(uint32_t index) {
    if (!renderer || index >= renderer->composition().layers.size()) return 0xffffffffu;
    return answer(twlite::to_json(renderer->composition().layers[index].content));
}

EXPORT(twl_image_ready) uint32_t twl_image_ready(int image, float width, float height) {
    if (!renderer) return answer("[]");
    return messages(renderer->image_ready(image, width, height));
}

// twl_size answers the width in CSS px above, and the height the document
// converged to below.
EXPORT(twl_size) uint64_t twl_size() {
    if (!renderer) return 0;
    return uint64_t(uint32_t(renderer->width())) << 32 | uint32_t(renderer->viewport_height());
}

EXPORT(twl_dirty) int twl_dirty() { return renderer && renderer->dirty() ? 1 : 0; }

EXPORT(twl_display_list) uint32_t twl_display_list() { return answer(renderer ? twlite::to_json(renderer->paint()) : "[]"); }

EXPORT(twl_damage) uint32_t twl_damage() { return answer(renderer ? renderer->damage_json() : "null"); }

EXPORT(twl_trim) void twl_trim() {
    if (renderer) renderer->trim();
}

EXPORT(twl_stats) uint32_t twl_stats() {
    if (!renderer) return answer("{}");
    const auto& s = renderer->stats();
    Json o = Json::object();
    o.set("serializeMs", s.serialize_ms).set("parseLayoutMs", s.parse_ms).set("passes", s.passes);
    o.set("htmlBytes", double(s.html_bytes)).set("builds", s.builds).set("patched", s.patched);
    o.set("viewportHeight", renderer->viewport_height());
    return answer(o.dump());
}

EXPORT(twl_html) uint32_t twl_html() { return answer(renderer ? renderer->last_html() : std::string()); }
