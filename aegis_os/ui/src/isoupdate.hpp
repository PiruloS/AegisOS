#pragma once
// 0.9.1: update AegisOS with an ISO, and the check for a new version at power-on. Pure logic, no SDL (tests/test_iso_ui.cpp).
// The daemon contract is docs/handover/update_091.md (commands update_iso_*, update_auto_*). Texts are Spanish without
// accents like the rest of the TV; i18n.hpp has the English. A daemon "detail" is never shown, only a text for its code.

#include "status.hpp"

#include <string>
#include <vector>

namespace aegis {
namespace isoui {

// status.update_auto / update_auto_get.auto
struct AutoState {
    bool enabled = true, checking = false, checked = false, newer = false;
    std::string latest, error;
};

inline AutoState parse_auto_obj(const std::string& o) {
    AutoState a;
    if (o.empty()) return a;
    a.enabled = detail::extract_bool(o, "enabled", true);
    a.checking = detail::extract_bool(o, "checking", false);
    a.checked = detail::extract_bool(o, "checked", false);
    a.newer = detail::extract_bool(o, "newer", false);
    a.latest = detail::extract_str(o, "latest", "");
    a.error = detail::extract_str(o, "error", "");
    return a;
}

inline AutoState from_status(const DaemonStatus& s) {
    AutoState a;
    a.enabled = s.ua_enabled;
    a.checking = s.ua_checking;
    a.checked = s.ua_checked;
    a.newer = s.ua_newer;
    a.latest = s.ua_latest;
    a.error = s.ua_error;
    return a;
}

// The row "Ultima busqueda" of Ajustes > Actualizar.
inline std::string auto_text(const AutoState& a) {
    if (!a.enabled) return "Apagada";
    if (a.checking) return "Buscando...";
    if (a.newer && !a.latest.empty()) return "Hay version nueva: " + a.latest;
    if (a.error == "no_network") return "Sin internet";
    if (!a.error.empty()) return "No se pudo buscar";
    return a.checked ? "Estas al dia" : "Todavia no se busco";
}

// update_iso_status.job
struct Job {
    bool present = false, running = false, done = false, ok = false, needs_reboot = false;
    std::string step, code, from_version, to_version, sig;
    int percent = 0;
};

inline Job parse_job(const std::string& json) {
    Job j;
    std::string o = detail::extract_slice(json, "job", '{', '}');
    if (o.empty()) return j;
    j.present = true;
    j.running = detail::extract_bool(o, "running", false);
    j.done = detail::extract_bool(o, "done", false);
    j.ok = detail::extract_bool(o, "ok", false);
    j.needs_reboot = detail::extract_bool(o, "needs_reboot", false);
    j.step = detail::extract_str(o, "step", "");
    j.code = detail::extract_str(o, "code", "");
    j.from_version = detail::extract_str(o, "from_version", "");
    j.to_version = detail::extract_str(o, "to_version", "");
    j.sig = detail::extract_str(o, "sig", "");
    j.percent = int(detail::extract_int(o, "percent", 0));
    if (j.percent < 0) j.percent = 0;
    if (j.percent > 100) j.percent = 100;
    return j;
}

// update_iso_probe.probe.is_aegis_iso
inline bool parse_probe(const std::string& json) {
    return detail::extract_bool(detail::extract_slice(json, "probe", '{', '}'), "is_aegis_iso", false);
}

// update_iso_scan.scan (the boot installer)
struct Install {
    std::string device, version, reason;
    bool can_update = false;
};
struct Scan {
    bool present = false, live = false;
    std::string iso_version, iso_sig;
    std::vector<Install> installs;
    const Install* find(const std::string& dev) const {
        for (const auto& i : installs)
            if (i.device == dev) return &i;
        return nullptr;
    }
};

inline Scan parse_scan(const std::string& json) {
    Scan s;
    std::string o = detail::extract_slice(json, "scan", '{', '}');
    if (o.empty()) return s;
    s.present = true;
    s.live = detail::extract_bool(o, "live", false);
    s.iso_version = detail::extract_str(o, "iso_version", "");
    s.iso_sig = detail::extract_str(o, "iso_sig", "none");
    for (const auto& x : detail::split_objects(detail::extract_slice(o, "installs", '[', ']'))) {
        Install i;
        i.device = detail::extract_str(x, "device", "");
        i.version = detail::extract_str(x, "version", "");
        i.reason = detail::extract_str(x, "reason", "");
        i.can_update = detail::extract_bool(x, "can_update", false);
        if (!i.device.empty()) s.installs.push_back(i);
    }
    return s;
}

// The text for a job.code (never the raw detail).
inline std::string error_text(const std::string& code) {
    if (code == "iso_unsigned") return "Esta ISO no esta firmada. Por seguridad no se puede instalar desde aqui.";
    if (code == "iso_bad_signature" || code == "bad_signature")
        return "La firma de esta ISO no es valida. Puede estar danada o ser falsa. No se instalo nada.";
    if (code == "iso_file_mismatch") return "La ISO esta danada. Bajala otra vez. No se instalo nada.";
    if (code == "downgrade") return "Esta ISO es mas vieja que la instalada.";
    if (code == "same_version") return "Esta ISO es la misma version que la instalada.";
    if (code == "no_space") return "Falta espacio libre en el disco para esta version.";
    if (code == "iso_mount_failed") return "No se pudo abrir la ISO.";
    if (code == "not_aegis_iso" || code == "not_allowed")
        return "Ese archivo no es una ISO de AegisOS en un pendrive o en la carpeta de datos.";
    if (code == "update_busy" || code == "update_pending") return "Ya hay una actualizacion en marcha o sin confirmar.";
    if (code == "legacy_install") return "Este AegisOS es muy antiguo y no puede actualizarse asi.";
    return "No se pudo actualizar. No se cambio nada.";
}

// Why a disk of the boot installer cannot be updated (Install.reason).
inline std::string reason_text(const std::string& reason) {
    if (reason == "legacy_install") return "Este AegisOS es muy antiguo y no se puede actualizar sin borrar. Puedes instalar nuevo.";
    if (reason == "downgrade") return "Esta ISO es mas vieja que lo instalado. Para volver atras usa Volver a la version anterior.";
    if (reason == "not_aegis_iso") return "Esta ISO no trae actualizacion.";
    return error_text(reason);
}

inline std::string step_text(const std::string& step) {
    if (step == "mount") return "Montando la ISO...";
    if (step == "signature") return "Comprobando la firma...";
    if (step == "verify") return "Comprobando los archivos...";
    if (step == "space") return "Mirando el espacio libre...";
    if (step == "write") return "Escribiendo la version nueva...";
    if (step == "activate") return "Dejando todo listo para probar...";
    if (step == "unmount") return "Cerrando la ISO...";
    return "Preparando...";
}

inline bool is_iso_path(const std::string& p) {
    if (p.size() < 4) return false;
    std::string e = p.substr(p.size() - 4);
    for (char& c : e) c = char(std::tolower(static_cast<unsigned char>(c)));
    return e == ".iso";
}

// A "instalacion_existente: ..." answer of install_start, as a text.
inline std::string install_error_text(const std::string& err) {
    if (err.rfind("instalacion_existente", 0) == 0) return "Ese disco ya tiene AegisOS. Elige Actualizar para conservar tus datos.";
    return err;
}

}  // namespace isoui
}  // namespace aegis
