"""Check results of a browser e2e run (standard library only, shared by the e2e scripts).

Every check is kept: a name used again in the same run gets a number ("name #2", "name #3"), so
a later pass of a repeated check never replaces an earlier FAIL: the scripts' all(...) over
results["checks"] sees every one. Tested by e2e/e2e_results_test.py (`make test`).
"""


def record(results, name, ok, detail=""):
    """Adds a check to results["checks"] and returns the name it was stored under."""
    checks = results.setdefault("checks", {})
    key, n = name, 1
    while key in checks:
        n += 1
        key = f"{name} #{n}"
    checks[key] = {"ok": bool(ok), "detail": detail}
    return key

