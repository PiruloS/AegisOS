import os
import unittest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
CHECK_EXTS = {".py", ".go", ".cpp", ".hpp", ".md", ".lst", ".Makefile"}


class EmojiHygieneTests(unittest.TestCase):
    def test_no_emojis_in_source_files(self):
        bad = []
        for dirpath, dirnames, filenames in os.walk(ROOT):
            dirnames[:] = [d for d in dirnames if d not in (".git", "__pycache__", "out")]
            for fn in filenames:
                _, ext = os.path.splitext(fn)
                if ext.lower() not in CHECK_EXTS and fn != "Makefile":
                    continue
                fp = os.path.join(dirpath, fn)
                with open(fp, "r", encoding="utf-8", errors="replace") as fh:
                    txt = fh.read()
                for idx, ch in enumerate(txt):
                    if ord(ch) > 0x2600:
                        bad.append((fp, idx, hex(ord(ch))))
                        break
        self.assertEqual(bad, [], f"Caracteres no ASCII de simbolo/emoji detectados: {bad}")


if __name__ == "__main__":
    unittest.main()
