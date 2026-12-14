"""Unit test of e2e/e2e_results.py (no browser): python3 -m unittest discover -s e2e -p '*_test.py'"""

import unittest

from e2e_results import record


class RecordTest(unittest.TestCase):
    def test_a_later_pass_keeps_an_earlier_fail(self):
        results = {"checks": {}}
        record(results, "sidebar preference answered 204", False, 500)
        record(results, "sidebar preference answered 204", True, 204)
        self.assertEqual(list(results["checks"]), ["sidebar preference answered 204", "sidebar preference answered 204 #2"])
        self.assertFalse(results["checks"]["sidebar preference answered 204"]["ok"])
        self.assertFalse(all(c["ok"] for c in results["checks"].values()))  # the scripts' exit status

    def test_numbers_continue_and_names_are_returned(self):
        results = {}
        keys = [record(results, "x", True) for _ in range(3)] + [record(results, "x #2", True)]
        self.assertEqual(keys, ["x", "x #2", "x #3", "x #2 #2"])

    def test_detail_and_truthiness(self):
        results = {}
        record(results, "a", "yes", {"n": 1})
        record(results, "b", 0, "zero")
        self.assertEqual(results["checks"]["a"], {"ok": True, "detail": {"n": 1}})
        self.assertEqual(results["checks"]["b"], {"ok": False, "detail": "zero"})


if __name__ == "__main__":
    unittest.main()
