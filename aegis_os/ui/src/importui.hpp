#pragma once
// 0.8.7: the import progress bar and the result of "Importar BIOS de esta carpeta" (contract: arcade.import_progress,
// docs/handover/import_088_go.md). No SDL here: tests/test_import.cpp. The texts are templates with {names}: they go
// through i18n.hpp (tr) first and the numbers are filled in after, so the English table has whole sentences.

#include "i18n.hpp"
#include "status.hpp"

#include <algorithm>
#include <string>
#include <vector>

namespace aegis {

struct BiosMissing {
    std::string label;
    std::vector<std::string> files;
};

struct ImportProgressUI {
    bool present = false;  // the daemon sent import_progress (an old aegisd does not: the TV says "Importando...")
    bool active = false, partial = false, canceled = false;
    std::string kind, phase, current, last_error;
    long long files_total = 0, files_done = 0, bytes_total = 0, bytes_done = 0, errors = 0;
    int eta_s = 0, percent = 0;
    bool has_bios = false;
    long long b_copied = 0, b_present = 0, b_unknown = 0, b_bad = 0;
    std::vector<BiosMissing> b_missing;
    // 0.9.0 R3: discs the daemon could not tell the console of: import_progress.unclassified[] = {name, path}
    std::vector<std::pair<std::string, std::string>> unclassified;
};

inline ImportProgressUI parse_import_progress(const std::string& arc_obj) {
    ImportProgressUI p;
    const std::string o = detail::extract_slice(arc_obj, "import_progress", '{', '}');
    if (o.empty()) return p;
    p.present = true;
    // bios_result is read apart and cut out, so its own fields do not mix with the bar's
    std::string head = o;
    const std::string br = detail::extract_slice(o, "bios_result", '{', '}');
    if (!br.empty()) {
        const size_t at = head.find(br);
        if (at != std::string::npos) head.erase(at, br.size());
        p.has_bios = true;
        p.b_copied = detail::extract_int(br, "copied", 0);
        p.b_present = detail::extract_int(br, "already_present", 0);
        p.b_unknown = detail::extract_int(br, "skipped_unknown", 0);
        p.b_bad = detail::extract_int(br, "bad_md5", 0);
        for (const auto& m : detail::split_objects(detail::extract_slice(br, "missing_needed_for_your_roms", '[', ']'))) {
            BiosMissing bm;
            bm.label = detail::extract_str(m, "label", detail::extract_str(m, "system", ""));
            bm.files = detail::split_strings(detail::extract_slice(m, "files", '[', ']'));
            if (!bm.label.empty()) p.b_missing.push_back(bm);
        }
    }
    for (const auto& u : detail::split_objects(detail::extract_slice(head, "unclassified", '[', ']'))) {
        const std::string path = detail::extract_str(u, "path", "");
        if (!path.empty()) p.unclassified.push_back({detail::extract_str(u, "name", path), path});
    }
    p.active = detail::extract_bool(head, "active", false);
    p.partial = detail::extract_bool(head, "total_partial", false);
    p.canceled = detail::extract_bool(head, "canceled", false);
    p.kind = detail::extract_str(head, "kind", "");
    p.phase = detail::extract_str(head, "phase", "");
    p.current = detail::extract_str(head, "current", "");
    p.last_error = detail::extract_str(head, "last_error", "");
    p.files_total = detail::extract_int(head, "files_total", 0);
    p.files_done = detail::extract_int(head, "files_done", 0);
    p.bytes_total = detail::extract_int(head, "bytes_total", 0);
    p.bytes_done = detail::extract_int(head, "bytes_done", 0);
    p.errors = detail::extract_int(head, "errors", 0);
    p.eta_s = int(detail::extract_int(head, "eta_seconds", 0));
    p.percent = int(std::clamp<long long>(detail::extract_int(head, "percent", 0), 0, 100));
    return p;
}

// Draw the bar while importing, or the final line when it just finished.
inline bool import_bar_visible(const ImportProgressUI& p) { return p.present && (p.active || p.phase == "listo"); }

namespace impfmt {

inline bool en() { return i18n::language() == "en"; }

// 1.234 (es) / 1,234 (en)
inline std::string num(long long n) {
    std::string d = std::to_string(n < 0 ? -n : n), out;
    const char sep = en() ? ',' : '.';
    for (size_t i = 0; i < d.size(); ++i) {
        if (i > 0 && (d.size() - i) % 3 == 0) out.push_back(sep);
        out.push_back(d[i]);
    }
    return (n < 0 ? "-" : "") + out;
}

// 12,3 (es) / 12.3 (en), in GB of 10^9 bytes
inline std::string gb(long long bytes) {
    const long long tenths = (std::max(0LL, bytes) + 50000000LL) / 100000000LL;
    return num(tenths / 10) + (en() ? "." : ",") + std::to_string(tenths % 10);
}

inline std::string fill(std::string t, const std::vector<std::pair<std::string, std::string>>& v) {
    for (const auto& kv : v) {
        const std::string key = "{" + kv.first + "}";
        for (size_t at = t.find(key); at != std::string::npos; at = t.find(key, at + kv.second.size())) t.replace(at, key.size(), kv.second);
    }
    return t;
}

inline std::string T(const char* es) {
    std::string buf;
    return i18n::tr(es, buf);
}

}  // namespace impfmt

inline std::string import_eta_text(int s) {
    if (s <= 0) return "";
    if (s < 60) return impfmt::T("menos de 1 min");
    return std::to_string((s + 59) / 60) + " min";
}

// The line under (or inside) the bar.
inline std::string import_progress_line(const ImportProgressUI& p) {
    using namespace impfmt;
    if (!p.present) return T("Importando...");
    const std::string done = num(p.files_done), total = num(std::max(p.files_total, p.files_done));
    if (p.phase == "listo") {
        if (p.canceled) return fill(T("Cancelado en {done} de {total}"), {{"done", done}, {"total", total}});
        if (p.errors > 0) return fill(T("Listo con {errors} errores. Ultimo: {last_error}"), {{"errors", num(p.errors)}, {"last_error", p.last_error}});
        return fill(T("Listo: {done} archivos"), {{"done", done}});
    }
    if (p.phase == "contando") return T("Contando archivos...");
    if (p.phase == "extrayendo") return fill(T("Extrayendo {current}"), {{"current", p.current}});
    if (p.phase == "bios") return fill(T("Importando BIOS {done} de {total}"), {{"done", done}, {"total", total}});
    if (p.phase == "caratulas") return fill(T("Copiando caratulas {done} de {total}"), {{"done", done}, {"total", total}});
    if (p.partial) return fill(T("Copiando {done} de {total}+ | contando..."), {{"done", done}, {"total", total}});
    if (p.bytes_total > 0 && p.eta_s > 0)
        return fill(T("Copiando {done} de {total} | {gb_done} de {gb_total} GB | quedan ~{eta}"),
                    {{"done", done}, {"total", total}, {"gb_done", gb(p.bytes_done)}, {"gb_total", gb(p.bytes_total)}, {"eta", import_eta_text(p.eta_s)}});
    if (p.bytes_total > 0)
        return fill(T("Copiando {done} de {total} | {gb_done} de {gb_total} GB"),
                    {{"done", done}, {"total", total}, {"gb_done", gb(p.bytes_done)}, {"gb_total", gb(p.bytes_total)}});
    return fill(T("Copiando {done} de {total}"), {{"done", done}, {"total", total}});
}

// 0..1 for the bar.
inline double import_fraction(const ImportProgressUI& p) {
    if (p.phase == "listo" && !p.canceled) return 1.0;
    return std::clamp(p.percent / 100.0, 0.0, 1.0);
}

// The result of a BIOS folder import (empty when there is none): one or two lines.
inline std::vector<std::string> bios_result_lines(const ImportProgressUI& p) {
    using namespace impfmt;
    std::vector<std::string> v;
    if (!p.has_bios) return v;
    v.push_back(fill(T("BIOS: {copied} copiadas, {already_present} ya estaban, {skipped_unknown} no reconocidas, {bad_md5} con MD5 malo"),
                     {{"copied", num(p.b_copied)}, {"already_present", num(p.b_present)}, {"skipped_unknown", num(p.b_unknown)}, {"bad_md5", num(p.b_bad)}}));
    if (p.b_missing.empty()) {
        v.push_back(T("No falta ninguna BIOS para tus juegos"));
    } else {
        std::string labels;
        for (const auto& m : p.b_missing) labels += (labels.empty() ? "" : ", ") + m.label;
        v.push_back(fill(T("Aun faltan para tus juegos: {labels}"), {{"labels", labels}}));
    }
    return v;
}

}  // namespace aegis
