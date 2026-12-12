import os
import sys
import tempfile
import unittest

sys.path.insert(0, os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "build"))

from aegis_build import tczrepo


class TczRepoTests(unittest.TestCase):
    def test_resolve_tree_substitutes_kernel_and_orders_deps(self):
        deps = {
            "aegis.tcz.dep": "sdl2.tcz\ninput-joystick-KERNEL.tcz\n",
            "sdl2.tcz.dep": "libGL.tcz\n",
            "input-joystick-6.6.8-tinycore64.tcz.dep": "",
            "libGL.tcz.dep": "",
        }

        def fake_fetch(url):
            key = url.rsplit("/", 1)[-1]
            return deps.get(key, "")

        with tempfile.TemporaryDirectory() as tmp:
            ordered = tczrepo.resolve_tree(["aegis"], tmp, fetch_fn=fake_fetch)
        self.assertEqual(
            ordered,
            ["libGL", "sdl2", "input-joystick-6.6.8-tinycore64", "aegis"],
        )


if __name__ == "__main__":
    unittest.main()
