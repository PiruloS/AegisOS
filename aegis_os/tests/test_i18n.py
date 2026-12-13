"""Keeps the English table honest: every Spanish key must really exist in the TV sources.

A key that is not found is a typo or a text that was changed in main.cpp (the translation would silently stop
working). Keys that are built from pieces at run time are listed in COMPOSED.
"""

import os
import re
import unittest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
SRC = os.path.join(ROOT, "ui", "src")

# Texts the program builds from parts (a number or a name goes in the middle), so they are not one literal.
COMPOSED = re.compile(
    # "TODAS LAS ROMS": the console wheel upper-cases "Todas las ROMs" when it draws it.
    r"^(Paso \d de 4|Asistente Inicial Aegis OS  \(Paso \d de 5\)|1 juego|1 mando conectado|Espanol|English|TODAS LAS ROMS)$"
)


# Names and units that read the same in Spanish and English (no entry needed in the table).
SAME_IN_BOTH = {
    "Atari 2600", "Atari 5200", "Atari 7800", "Atari Lynx", "Atari800", "Atomiswave", "Beetle Cygne", "Beetle NGP",
    "Beetle PCE", "ColecoVision", "Dreamcast", "FBNeo", "FCEUmm", "Famicom Disk", "Flycast", "FreeIntv", "Gambatte",
    "Game Boy", "Game Boy Advance", "Game Boy Color", "Game Gear", "Genesis Plus", "Handy", "Intellivision",
    "MAME / FBNeo", "MAME 2003-Plus", "Master System", "Mednafen VB", "Mega Drive", "Multi-Sistema", "Mupen64Plus",
    "NGP Color", "Neo Geo", "Neo Geo Pocket", "Nintendo 64", "PC Engine", "PCSX ReARMed", "PicoDrive", "PlayStation",
    "ProSystem", "Sega 32X", "Sega CD", "Snes9x", "Stella", "Super Nintendo", "SuperGrafx", "VecX", "Vectrex",
    "Virtual Boy", "WonderSwan", "Aegis Classic", "Aegis OS", "Aegis Virtual Pad", "Launcher", "Default", "Auto...",
    "Bluetooth", "Bluetooth: ", "Wi-Fi", "Wi-Fi: ", "Ethernet ", "Scraper (", "App ID: ", "Apps/BIOS/Config",
    "Auto-favicon", "Options", "Share", "View (Select)", "PIN %s (%s:8765)", "Idioma: Espanol", "Language: English",
    " ROMs", " ROMs, ", " apps", " min", " s", " packs, ", " visible",
    # wave 7: units and button names that read the same in both languages
    " ms", " d ", " h", " h ", "Select", "Start", "Normal",
}


# Lowercase words that are not shown text (protocol words that happen to hold a space).
LOWER_OK = {"no space", "disk full", "read only", "permission denied", "operation not permitted", "no such file",
            "not found", "timed out", "i/o timeout"}  # English fragments of daemon errors the TV matches, not shown


def read(name):
    with open(os.path.join(SRC, name), encoding="utf-8") as fh:
        return fh.read()


def pairs(block_name, text):
    m = re.search(r"inline const Pair\* %s\(size_t\* n\) \{(.*?)\*n = sizeof" % block_name, text, re.S)
    assert m, block_name
    return re.findall(r'\{"((?:[^"\\]|\\.)*)",\s*"((?:[^"\\]|\\.)*)"\}', m.group(1))


class I18nTable(unittest.TestCase):
    def setUp(self):
        self.i18n = read("i18n.hpp")
        # Every source of the TV except the table itself (main.cpp, status.hpp and the pad screens' .hpp files).
        names = [n for n in sorted(os.listdir(SRC)) if n.endswith((".cpp", ".hpp")) and n != "i18n.hpp"]
        self.sources = "".join(read(n) for n in names)
        # Texts of the daemon that the TV shows and translates (launch errors): they live in Go files.
        for rel in ("internal/arcade/launch_error.go", "internal/arcade/launcher.go", "internal/arcade/hang.go"):
            with open(os.path.join(ROOT, *rel.split("/")), encoding="utf-8") as fh:
                self.sources += fh.read()

    def test_every_key_exists_in_the_sources(self):
        missing = []
        for table in ("exact_table", "prefix_table", "suffix_table"):
            for es, _ in pairs(table, self.i18n):
                if COMPOSED.match(es):
                    continue
                if es not in self.sources:
                    missing.append((table, es))
        self.assertEqual(missing, [], "keys not found in main.cpp / status.hpp (typo or text changed)")

    def test_pad_screen_texts_are_in_the_table(self):
        """M-4: the other direction. Every Spanish text written in padlogic.hpp / padscreens.hpp must be a key
        of the table (exact), or start with a prefix key, or end with a suffix key. Only literals that look like
        a shown text are checked: they start with a capital letter or a space and have a lowercase letter."""
        exact = {es for es, _ in pairs("exact_table", self.i18n)}
        prefixes = [es for es, _ in pairs("prefix_table", self.i18n)]
        suffixes = [es for es, _ in pairs("suffix_table", self.i18n)]
        # Same in both languages (the unit of the "Salta en: N s" countdown).
        not_text = {" s"}
        missing = []
        for name in ("padlogic.hpp", "padscreens.hpp"):
            code = re.sub(r"//[^\n]*", "", read(name))
            for lit in re.findall(r'"((?:[^"\\\n]|\\.)*)"', code):
                if not re.match(r"^[A-Z ]", lit) or not re.search(r"[a-z]", lit) or "\\" in lit or lit in not_text:
                    continue
                if lit in exact or any(lit.startswith(p) for p in prefixes) or any(lit.endswith(s) for s in suffixes):
                    continue
                missing.append((name, lit))
        self.assertEqual(missing, [], "texts of the pad screens that are not in the i18n table")

    def test_every_visible_text_of_the_tv_is_in_the_table(self):
        """Wave 5, both directions: a Spanish text written in any TV source (main.cpp, status.hpp, the screens) must
        be a key of the table (exact), start with a prefix key or end with a suffix key. Same shape rule as the pad
        screens test: it starts with a capital letter or a space and has a lowercase letter. A literal with %d is
        matched against the keys with the number filled in. SAME_IN_BOTH lists names that read the same in both
        languages (consoles, emulator cores, brands, units). A new visible text with no entry fails here."""
        exact = {es for es, _ in pairs("exact_table", self.i18n)}
        prefixes = [es for es, _ in pairs("prefix_table", self.i18n)]
        suffixes = [es for es, _ in pairs("suffix_table", self.i18n)]
        missing = []
        for name in sorted(os.listdir(SRC)):
            # settingsmenu.hpp holds both languages in one table; tests/test_settingsmenu.cpp checks it.
            if name in ("i18n.hpp", "settingsmenu.hpp") or not name.endswith((".cpp", ".hpp")):
                continue
            code = re.sub(r"//[^\n]*", "", read(name))
            for lit in re.findall(r"\"((?:[^\"\\\n]|\\.)*)\"", code):
                if not re.match(r"^[A-Z ]", lit) or not re.search(r"[a-z]", lit) or "\\" in lit:
                    continue
                if lit in SAME_IN_BOTH or lit in exact:
                    continue
                if any(lit.startswith(p) for p in prefixes) or any(lit.endswith(s) for s in suffixes):
                    continue
                if "%d" in lit and any(re.fullmatch(re.escape(lit).replace("%d", r"\d+"), k) for k in exact):
                    continue
                missing.append((name, lit))
        self.assertEqual(missing, [], "visible texts of the TV with no entry in the i18n table")

    def test_lowercase_phrases_and_multiline_texts_are_in_the_table(self):
        """W5 fix M-2 (a known limit stays: the key is the Spanish text, a missing key shows Spanish). This test
        closes the gap the capital-letter rule left: in status.hpp and the screen .hpp files, a lowercase phrase
        of two or more words (the explain_* sentences) and a text with \\n (its lines are checked one by one)
        must be in the table too."""
        exact = {es for es, _ in pairs("exact_table", self.i18n)}
        prefixes = [es for es, _ in pairs("prefix_table", self.i18n)]
        suffixes = [es for es, _ in pairs("suffix_table", self.i18n)]
        # Code-like literals: commands, shell lines, keys, file names, protocol words.
        not_text = re.compile(r"^[a-z0-9_./:%\-=\"{}\[\], ]*$")
        missing = []
        for name in ("status.hpp", "padlogic.hpp", "padscreens.hpp", "backupscreens.hpp"):
            path = os.path.join(SRC, name)
            if not os.path.exists(path):
                continue
            code = re.sub(r"//[^\n]*", "", read(name))
            for lit in re.findall(r"\"((?:[^\"\\\n]|\\.)*)\"", code):
                parts = [p for p in lit.split("\\n")] if "\\n" in lit else [lit]
                for raw_part in parts:
                    part = raw_part.strip()
                    if not re.search(r"[a-z]{3}", part) or " " not in part:
                        continue
                    if "\\" in part or "%s" in part and not re.search(r"[a-z]{4,} [a-z]{3,}", part):
                        continue
                    if re.match(r"^[A-Z]", part) and "\\n" not in lit:
                        continue  # capital-letter texts: the test above checks them
                    if part in SAME_IN_BOTH or part in exact:
                        continue
                    if any(raw_part.startswith(p) for p in prefixes) or any(raw_part.endswith(s) for s in suffixes):
                        continue
                    if "%d" in part and any(re.fullmatch(re.escape(part).replace("%d", r"\d+"), k) for k in exact):
                        continue
                    missing.append((name, part))
        missing = [m for m in missing if m[1] not in LOWER_OK]
        self.assertEqual(missing, [], "lowercase or multi-line texts with no entry in the i18n table")
    def test_launch_error_todo_sentences_are_in_the_table(self):
        """The "Que hacer: ..." sentence of every launch error code (launch_error.go) has an English entry."""
        exact = {es for es, _ in pairs("exact_table", self.i18n)}
        with open(os.path.join(ROOT, "internal", "arcade", "launch_error.go"), encoding="utf-8") as fh:
            go = fh.read()
        todos = re.findall(r"\"(Que hacer: [a-z][^\"]+)\"", go)
        self.assertGreaterEqual(len(todos), 5)
        self.assertEqual([t for t in todos if t not in exact], [])

    def test_no_duplicate_or_empty_entries(self):
        for table in ("exact_table", "prefix_table", "suffix_table"):
            seen = set()
            for es, en in pairs(table, self.i18n):
                self.assertTrue(es and en, (table, es))
                self.assertNotIn(es, seen, "duplicate key in %s: %r" % (table, es))
                seen.add(es)

    def test_translation_keeps_placeholders(self):
        for es, en in pairs("exact_table", self.i18n):
            for token in ("%d", "%s", "http://"):
                self.assertEqual(token in es, token in en, "%r lost or gained %r" % (es, token))


if __name__ == "__main__":
    unittest.main()
