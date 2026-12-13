"""Review 0.9.0 (M-1, M-5, M-6): the TV script and the policy keep to what was fixed."""
import os
import re
import unittest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
TVJS = os.path.join(ROOT, "assets", "brave_aegis_tv", "tv.js")


class TvJsTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        with open(TVJS, encoding="utf-8") as fh:
            cls.src = fh.read()

    def test_pad_off_with_any_fullscreen_element(self):
        self.assertNotIn('fs.tagName === "VIDEO"', self.src)
        m = re.search(r"function padTick\(now\) \{.*?\n  \}\n", self.src, re.S)
        self.assertTrue(m)
        self.assertIn("if (playerOnScreen()) return;", m.group(0))

    def test_page_keys_leave_players_alone(self):
        self.assertIn("function playerOnScreen()", self.src)
        for key in ('e.key === "PageDown" && !playerOnScreen()', 'e.key === "PageUp" && !playerOnScreen()'):
            self.assertIn(key, self.src)
        self.assertRegex(self.src, r'"Home" \|\| e\.key === "End"\) && !isEditable\(document\.activeElement\) && !playerOnScreen\(\)')

    def test_policy_never_opens_every_site(self):
        for rel in (("internal", "apps", "favicon.go"), ("build", "aegis_build", "cpio.py")):
            with open(os.path.join(ROOT, *rel), encoding="utf-8") as fh:
                src = fh.read()
            self.assertNotIn('"http://*"', src, rel)
            self.assertNotIn('"https://*"', src, rel)


if __name__ == "__main__":
    unittest.main()