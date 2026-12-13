// 0.8.7: the import progress bar and the BIOS folder result (importui.hpp), with answers shaped like
// docs/handover/import_088_go.md. g++ -std=c++17 -Iui/src ui/tests/test_import.cpp
#include <cassert>
#include <cstdio>

#include "importui.hpp"

using namespace aegis;

static const char* kCopy = R"({"games_rev":3,"import_progress":{"active":true,"kind":"explorer","phase":"copiando","files_total":9146,"files_done":1234,"bytes_total":28991029248,"bytes_done":13261889126,"current":"Sonic (USA).md","started_at":1797120000,"eta_seconds":480,"total_partial":false,"percent":45,"errors":0,"last_error":"","canceled":false},"count":3})";

static const char* kBios = R"({"import_progress":{"active":false,"kind":"bios","phase":"listo","files_total":140,"files_done":140,"bytes_total":0,"bytes_done":0,"current":"","eta_seconds":0,"total_partial":false,"percent":100,"errors":0,"last_error":"","canceled":false,"bios_result":{"dir":"BIOS_PACK","copied":14,"already_present":3,"skipped_unknown":120,"ignored":2,"bad_md5":1,"bad_md5_files":["scph1001.bin"],"failed":0,"errors":[],"warnings":[],"missing_needed_for_your_roms":[{"system":"segacd","label":"Sega CD EE.UU.","level":"required","files":["bios_CD_U.bin"]}],"canceled":false}}})";

int main() {
    i18n::set_language("es");
    ImportProgressUI p = parse_import_progress(kCopy);
    assert(p.present && p.active && import_bar_visible(p) && p.percent == 45 && p.files_total == 9146);
    std::string l = import_progress_line(p);
    std::printf("%s\n", l.c_str());
    assert(l == "Copiando 1.234 de 9.146 | 13,3 de 29,0 GB | quedan ~8 min");
    assert(import_fraction(p) > 0.44 && import_fraction(p) < 0.46);
    // no ETA yet
    p.eta_s = 0;
    assert(import_progress_line(p) == "Copiando 1.234 de 9.146 | 13,3 de 29,0 GB");
    p.eta_s = 30;
    assert(import_progress_line(p).find("menos de 1 min") != std::string::npos);
    p.partial = true;
    assert(import_progress_line(p) == "Copiando 1.234 de 9.146+ | contando...");
    p.partial = false;
    p.phase = "contando";
    assert(import_progress_line(p) == "Contando archivos...");
    p.phase = "extrayendo";
    assert(import_progress_line(p) == "Extrayendo Sonic (USA).md");
    p.phase = "listo";
    p.canceled = true;
    assert(import_progress_line(p) == "Cancelado en 1.234 de 9.146");
    p.canceled = false;
    p.errors = 2;
    p.last_error = "disco lleno";
    assert(import_progress_line(p) == "Listo con 2 errores. Ultimo: disco lleno");
    p.errors = 0;
    assert(import_progress_line(p) == "Listo: 1.234 archivos" && import_fraction(p) == 1.0);
    // English: whole sentences and English number format
    i18n::set_language("en");
    ImportProgressUI q = parse_import_progress(kCopy);
    std::printf("%s\n", import_progress_line(q).c_str());
    assert(import_progress_line(q) == "Copying 1,234 of 9,146 | 13.3 of 29.0 GB | ~8 min left");
    i18n::set_language("es");
    // old aegisd: no import_progress -> "Importando..."
    ImportProgressUI old = parse_import_progress(R"({"import":{"importing":true}})");
    assert(!old.present && !import_bar_visible(old) && import_progress_line(old) == "Importando...");
    // BIOS folder result
    ImportProgressUI b = parse_import_progress(kBios);
    assert(b.present && !b.active && import_bar_visible(b) && b.has_bios);
    assert(b.files_total == 140 && b.b_copied == 14 && b.b_bad == 1 && b.b_missing.size() == 1);
    auto lines = bios_result_lines(b);
    for (const auto& s : lines) std::printf("%s\n", s.c_str());
    assert(lines.size() == 2);
    assert(lines[0] == "BIOS: 14 copiadas, 3 ya estaban, 120 no reconocidas, 1 con MD5 malo");
    assert(lines[1] == "Aun faltan para tus juegos: Sega CD EE.UU.");
    b.b_missing.clear();
    assert(bios_result_lines(b)[1] == "No falta ninguna BIOS para tus juegos");
    i18n::set_language("en");
    assert(bios_result_lines(b)[0] == "BIOS: 14 copied, 3 already there, 120 not recognised, 1 bad MD5");
    std::puts("test_import ok");
    return 0;
}
