#pragma once
// 0.9.0 R2 (A#9): the on-screen keyboard with three pages: letters, symbols and accents.
// Every page has 5 rows (the code that moves the cursor keeps using 5). Keys are UTF-8 text; the special keys are
// "MAY" (capitals), "Borrar", "Espacio", "Ocultar", "Aceptar" and the page keys "#+=", "ABC", "áé".
// Pure logic, no SDL: tests/test_r2_tv2.cpp.

#include <string>
#include <vector>

namespace aegis {
namespace osk {

enum Page { LETTERS = 0, SYMBOLS = 1, ACCENTS = 2, kPages = 3 };
constexpr int kRows = 5;

struct Board {
    int page = LETTERS;
    bool caps = false;
};

using Row = std::vector<std::string>;

inline const std::vector<Row>& rows(int page) {
    static const std::vector<Row> letters = {
        {"1", "2", "3", "4", "5", "6", "7", "8", "9", "0", "-", "_"},
        {"q", "w", "e", "r", "t", "y", "u", "i", "o", "p", "/"},
        {"a", "s", "d", "f", "g", "h", "j", "k", "l", "@"},
        {"MAY", "z", "x", "c", "v", "b", "n", "m", ".", ":"},
        {".com", "Espacio", "Borrar", "Aceptar", "Ocultar", "#+=", "\xC3\xA1\xC3\xA9"},
    };
    static const std::vector<Row> symbols = {
        {"!", "@", "#", "$", "%", "^", "&", "*", "(", ")", "-", "_"},
        {"+", "=", "[", "]", "{", "}", "<", ">", "|", "\\", "~", "`"},
        {"?", "\xC2\xBF", "\xC2\xA1", "/", ";", ":", "'", "\"", ",", ".", "\xE2\x82\xAC", "\xC2\xA3"},
        {"ABC", "\xC2\xB0", "\xC2\xA9", "\xC2\xAC", "\xC2\xB7", "\xC2\xBA", "\xC2\xAA", "\xC2\xA5"},
        {".com", "Espacio", "Borrar", "Aceptar", "Ocultar", "ABC", "\xC3\xA1\xC3\xA9"},
    };
    static const std::vector<Row> accents = {
        {"\xC3\xA1", "\xC3\xA9", "\xC3\xAD", "\xC3\xB3", "\xC3\xBA", "\xC3\xBC", "\xC3\xB1", "\xC2\xBF", "\xC2\xA1"},
        {"\xC3\xA0", "\xC3\xA8", "\xC3\xAC", "\xC3\xB2", "\xC3\xB9", "\xC3\xA2", "\xC3\xAA", "\xC3\xAE", "\xC3\xB4", "\xC3\xBB", "\xC3\xA7", "\xC3\x9F"},
        {"\xC3\xA4", "\xC3\xAB", "\xC3\xAF", "\xC3\xB6", "\xC3\xA3", "\xC3\xB5", "\xC3\xA5", "\xC3\xB8", "\xC3\xA6"},
        {"MAY", "@", "-", "_", ".", ":", "/"},
        {".com", "Espacio", "Borrar", "Aceptar", "Ocultar", "ABC", "#+="},
    };
    if (page == SYMBOLS) return symbols;
    if (page == ACCENTS) return accents;
    return letters;
}

inline int row_count(int page, int row) {
    const auto& r = rows(page);
    if (row < 0 || row >= int(r.size())) return 0;
    return int(r[size_t(row)].size());
}

inline const std::string& key_at(int page, int row, int col) {
    static const std::string none;
    const auto& r = rows(page);
    if (row < 0 || row >= int(r.size()) || col < 0 || col >= int(r[size_t(row)].size())) return none;
    return r[size_t(row)][size_t(col)];
}

// Capital of one key: a-z and the Latin-1 letters (2 bytes C3 xx). Anything else stays.
inline std::string upper(const std::string& k) {
    if (k.size() == 1 && k[0] >= 'a' && k[0] <= 'z') return std::string(1, char(k[0] - 'a' + 'A'));
    if (k.size() == 2 && (unsigned char)k[0] == 0xC3) {
        const unsigned char b = (unsigned char)k[1];
        if (b >= 0xA0 && b <= 0xBE && b != 0xB7) return std::string{k[0], char(b - 0x20)};
    }
    return k;
}

// Label drawn on the key: the capital when caps is on, "MAY*" for the lit caps key.
inline std::string label(const std::string& k, bool caps) {
    if (k == "MAY") return caps ? "MAY*" : "MAY";
    return caps ? upper(k) : k;
}

// Removes the last character (a whole UTF-8 letter, not one byte).
inline void pop_utf8(std::string& s) {
    if (s.empty()) return;
    size_t n = s.size() - 1;
    while (n > 0 && ((unsigned char)s[n] & 0xC0) == 0x80) --n;
    s.erase(n);
}

enum class Act { NONE, CLOSE, ACCEPT };

// Presses one key. Edits buf (never past max_len bytes) and the board. CLOSE = hide, ACCEPT = accept and hide.
inline Act press(const std::string& key, Board& b, std::string& buf, size_t max_len) {
    if (key.empty()) return Act::NONE;
    if (key == "MAY") { b.caps = !b.caps; return Act::NONE; }
    if (key == "#+=") { b.page = SYMBOLS; return Act::NONE; }
    if (key == "ABC") { b.page = LETTERS; return Act::NONE; }
    if (key == "\xC3\xA1\xC3\xA9") { b.page = ACCENTS; return Act::NONE; }
    if (key == "Borrar") { pop_utf8(buf); return Act::NONE; }
    if (key == "Espacio") { if (buf.size() < max_len) buf.push_back(' '); return Act::NONE; }
    if (key == "Ocultar") return Act::CLOSE;
    if (key == "Aceptar") return Act::ACCEPT;
    const std::string ins = b.caps ? upper(key) : key;
    if (buf.size() + ins.size() <= max_len) buf += ins;
    return Act::NONE;
}

}  // namespace osk
}  // namespace aegis
