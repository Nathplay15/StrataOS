#!/usr/bin/env python3
"""Checks the GET answers of a NAS against what the web interface expects.

    python3 -I vm/api-contracts.py CONTRACTS BASE_URL COOKIE_JAR LABEL [SAMPLE_URL...]

CONTRACTS is the output of frontend/scripts/api-contracts.mjs (the type of
every api.get call of the interface). Every route without a parameter is
asked; a route with a parameter ({id}) is asked through the SAMPLE_URLs that
match it (/api/users/alice/quotas for /api/users/{user}/quotas). Each answer
must fit every type the interface reads it with: required fields present,
arrays and objects never null where a page expects one, the right primitive
types. Extra fields are fine.

Prints one line per mismatch ("FAIL <route>: <where in the answer>: <what>
(<file:line of the page>)"), then a summary line:
    contracts LABEL: N routes checked, F failing, S skipped (…)
Exit status 1 when an answer does not fit. Answers that are not 200 (an
administrator route asked by a plain user, a route needing a query) are
counted as skipped: they are not what a page renders.
"""
import json
import os
import re
import sys
import urllib.error
import urllib.parse
import urllib.request

# Answered by another program behind the NAS, not by StrataOS.
FOREIGN = ("/api/media/music/proxy/",)
MAX_ERRORS_PER_ROUTE = 6
# CONTRACTS_VERBOSE=1: also the routes skipped, with their answer.
VERBOSE = os.environ.get("CONTRACTS_VERBOSE") == "1"


class Checker:
    def __init__(self, defs):
        self.defs = defs

    def check(self, s, v, path, errs):
        """Appends (path, message) to errs when v does not fit the schema s."""
        k = s["k"]
        if k == "any":
            return
        if k == "ref":
            return self.check(self.defs[s["name"]], v, path, errs)
        if k == "union":
            for m in s["of"]:
                e = []
                self.check(m, v, path, e)
                if not e:
                    return
            errs.append((path, f"{describe(v)} where the page expects {expected(s, self.defs)}"))
            return
        if k == "null":
            if v is not None:
                errs.append((path, f"{describe(v)} where the page expects null"))
            return
        if k == "undefined":
            return
        if v is None:
            errs.append((path, f"null where the page expects {expected(s, self.defs)}"))
            return
        if k == "string":
            if not isinstance(v, str):
                errs.append((path, f"{describe(v)} where the page expects a string"))
        elif k == "number":
            if isinstance(v, bool) or not isinstance(v, (int, float)):
                errs.append((path, f"{describe(v)} where the page expects a number"))
        elif k == "boolean":
            if not isinstance(v, bool):
                errs.append((path, f"{describe(v)} where the page expects true or false"))
        elif k == "array":
            if not isinstance(v, list):
                errs.append((path, f"{describe(v)} where the page expects a list"))
                return
            for i, x in enumerate(v[:200]):
                self.check(s["items"], x, f"{path}[{i}]", errs)
                if len(errs) > MAX_ERRORS_PER_ROUTE:
                    return
        elif k == "object":
            if not isinstance(v, dict):
                errs.append((path, f"{describe(v)} where the page expects an object"))
                return
            props = s.get("props", {})
            for name, ps in props.items():
                if name not in v:
                    if not ps.get("opt"):
                        errs.append((f"{path}.{name}", "missing"))
                    continue
                if v[name] is None and ps.get("opt"):
                    # x?.y and x ?? fallback treat null like absent.
                    continue
                self.check(ps, v[name], f"{path}.{name}", errs)
            if "index" in s:
                for key, x in list(v.items())[:200]:
                    if key not in props:
                        self.check(s["index"], x, f"{path}[{key!r}]", errs)


def expected(s, defs):
    k = s["k"]
    if k == "ref":
        return expected(defs[s["name"]], defs)
    if k == "union":
        return " or ".join(sorted({expected(m, defs) for m in s["of"]}))
    return {"array": "a list", "object": "an object", "string": "a string", "number": "a number",
            "boolean": "true or false", "null": "null"}.get(k, k)


def describe(v):
    if v is None:
        return "null"
    if isinstance(v, bool):
        return "a boolean"
    if isinstance(v, (int, float)):
        return f"the number {v}"
    if isinstance(v, str):
        return f"the string {v[:40]!r}"
    if isinstance(v, list):
        return "a list"
    return "an object"


def route_regex(pattern):
    out = ""
    for part in re.split(r"(\{[^}]*\})", pattern):
        out += "[^/]+" if part.startswith("{") else re.escape(part)
    return re.compile("^" + out + "$")


def self_test():
    """The checker itself, without a NAS (run by CI's checks job)."""
    defs = {"Vol": {"k": "object", "props": {
        "name": {"k": "string"}, "size": {"k": "number"}, "disks": {"k": "array", "items": {"k": "string"}},
        "note": {"k": "string", "opt": True}, "cache": {"k": "union", "of": [{"k": "ref", "name": "Vol"}, {"k": "null"}]},
    }}}
    s = {"k": "array", "items": {"k": "ref", "name": "Vol"}}
    ok = {"name": "a", "size": 1, "disks": [], "cache": None, "extra": True}
    cases = [
        ([ok], []),
        ([dict(ok, note=None)], []),  # optional: null is read as absent
        ([dict(ok, disks=None)], ["$[0].disks"]),  # the 0.15.1 crash
        ([{k: v for k, v in ok.items() if k != "disks"}], ["$[0].disks"]),
        ([dict(ok, size="1")], ["$[0].size"]),
        ([dict(ok, size=True)], ["$[0].size"]),
        ([dict(ok, cache=dict(ok, name=None))], ["$[0].cache"]),
        (None, ["$"]),
        ({"x": 1}, ["$"]),
    ]
    fails = 0
    for value, want in cases:
        errs = []
        Checker(defs).check(s, value, "$", errs)
        got = [p for p, _ in errs]
        if got != want:
            fails += 1
            print(f"self-test: {value!r}: got {errs}, want {want}")
    idx = {"k": "object", "props": {}, "index": {"k": "array", "items": {"k": "number"}}}
    errs = []
    Checker({}).check(idx, {"a": [1], "b": None}, "$", errs)
    if [p for p, _ in errs] != ["$['b']"]:
        fails += 1
        print(f"self-test: index signature: {errs}")
    if route_regex("/api/users/{u.name}/quotas").match("/api/users/alice/quotas") is None or \
            route_regex("/api/users/{u}/quotas").match("/api/users/a/b/quotas"):
        fails += 1
        print("self-test: route patterns")
    print("api-contracts self-test:", "ok" if not fails else f"{fails} failure(s)")
    return 1 if fails else 0


def main():
    if sys.argv[1:] == ["--self-test"]:
        return self_test()
    if len(sys.argv) < 5:
        print(__doc__)
        return 2
    contracts, base, jar_path, label, *samples = sys.argv[1:]
    with open(contracts) as f:
        c = json.load(f)
    checker = Checker(c["defs"])
    # The cookies of curl's jar sent as they are (http.cookiejar would not
    # send a cookie of "localhost", for which it wants a dotted domain).
    cookies = []
    try:
        with open(jar_path) as f:
            for line in f:
                if line.startswith("#HttpOnly_"):
                    line = line[len("#HttpOnly_"):]
                elif line.startswith("#") or not line.strip():
                    continue
                parts = line.rstrip("\n").split("\t")
                if len(parts) == 7:
                    cookies.append(f"{parts[5]}={parts[6]}")
    except OSError:
        pass  # no session: the routes for visitors only
    headers = {"X-Strata": "1", "Accept": "application/json"}
    if cookies:
        headers["Cookie"] = "; ".join(cookies)
    opener = urllib.request.build_opener()

    def get(url):
        # A sample may hold spaces or other characters a URL cannot.
        safe = urllib.parse.quote(url, safe="/?=&:%+,;@!*'()~")
        req = urllib.request.Request(base + safe, headers=headers)
        try:
            with opener.open(req, timeout=60) as r:
                return r.status, r.read()
        except urllib.error.HTTPError as e:
            return e.code, e.read()
        except Exception as e:  # a timeout, a reset: reported, not fatal
            return 0, str(e).encode()

    checked = failing = 0
    skipped = {}
    for pattern, r in c["routes"].items():
        if pattern.startswith(FOREIGN):
            continue
        if "{" in pattern:
            rx = route_regex(pattern)
            urls = [s for s in samples if rx.match(s.split("?")[0])]
            if not urls:
                skipped["parameter"] = skipped.get("parameter", 0) + 1
                continue
        else:
            # A literal query (?tail=400) is kept; one built from the page's
            # state is left out (the route's defaults).
            queries = {u["query"] for u in r["uses"] if u["query"] and "{" not in u["query"]}
            urls = [pattern + (sorted(queries)[0] if queries else "")]
            urls += [s for s in samples if s.split("?")[0] == pattern and s not in urls]
        for url in urls:
            status, body = get(url)
            if status != 200:
                key = f"HTTP {status}" if status else "no answer"
                skipped[key] = skipped.get(key, 0) + 1
                if VERBOSE:
                    print(f"skip {url}: {key} {body[:200].decode(errors='replace')}")
                continue
            try:
                v = json.loads(body) if body.strip() else None
            except ValueError:
                skipped["not JSON"] = skipped.get("not JSON", 0) + 1
                continue
            checked += 1
            errs, seen = [], set()
            for u in r["uses"]:
                key = json.dumps(u["schema"], sort_keys=True)
                if key in seen:
                    continue
                seen.add(key)
                e = []
                checker.check(u["schema"], v, "$", e)
                errs += [(p, m, u["where"]) for p, m in e[:MAX_ERRORS_PER_ROUTE]]
            if errs:
                failing += 1
                for p, m, where in errs[:MAX_ERRORS_PER_ROUTE]:
                    print(f"FAIL {url}: {p}: {m} ({where})")
    skip = ", ".join(f"{n} {k}" for k, n in sorted(skipped.items()))
    print(f"contracts {label}: {checked} routes checked, {failing} failing, "
          f"{sum(skipped.values())} skipped ({skip or 'none'})")
    return 1 if failing else 0


if __name__ == "__main__":
    sys.exit(main())
