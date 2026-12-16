#!/usr/bin/env python3
"""Splits the sections of the full end-to-end suite (vm/e2e.d/*.sh) into shards.

  e2e-shard.py <i/N> <weights file> <section file>...   names of shard i, in the given order
  e2e-shard.py --list <N> <weights file> <section file>...   every shard with its estimated time

The weights file (vm/e2e-shards.txt) gives each section its measured duration
in seconds and its constraints:
  <file> <seconds> [every] [with:<file>[,<file>...]]
  every       run by every shard, before its own sections (state the others use)
  with:X,Y    in the same shard as X and Y (a section that needs their state)
A section missing from the file weighs DEFAULT seconds. Groups (sections tied
by "with") go, heaviest first, to the shard with the least time so far (ties:
the lowest shard, then the first name): the same input always gives the same
split. A shard runs its sections in the order of the section files given (the
order of the whole suite), so a section still comes after the ones it needs.
"""
import os
import sys

DEFAULT = 60


def load(path):
    weights, every, ties = {}, set(), {}
    with open(path) as fh:
        for no, line in enumerate(fh, 1):
            line = line.split("#", 1)[0].split()
            if not line:
                continue
            name = line[0]
            try:
                weights[name] = int(line[1])
            except (IndexError, ValueError):
                sys.exit(f"{path}:{no}: expected '<file> <seconds> [every] [with:<file>,...]'")
            for opt in line[2:]:
                if opt == "every":
                    every.add(name)
                elif opt.startswith("with:"):
                    ties.setdefault(name, set()).update(x for x in opt[5:].split(",") if x)
                else:
                    sys.exit(f"{path}:{no}: unknown option {opt}")
    return weights, every, ties


def split(n, weights, every, ties, names):
    known = set(names)
    for name in sorted(set(weights) - known):
        print(f"e2e-shard: {name} is in the weights file but not a section", file=sys.stderr)
    parent = {x: x for x in names}

    def root(x):
        while parent[x] != x:
            parent[x] = parent[parent[x]]
            x = parent[x]
        return x

    for name, others in ties.items():
        for other in others:
            if name not in known or other not in known:
                sys.exit(f"e2e-shard: unknown section in with: {name} -> {other}")
            if other in every or name in every:
                continue  # every shard has it already
            parent[root(name)] = root(other)
    groups = {}
    for name in sorted(names):
        if name not in every:
            groups.setdefault(root(name), []).append(name)
    weight = lambda g: sum(weights.get(x, DEFAULT) for x in g)
    base = sum(weights.get(x, DEFAULT) for x in every)
    load_ = [base] * n
    shard_of = {}
    for g in sorted(groups.values(), key=lambda g: (-weight(g), g[0])):
        i = min(range(n), key=lambda k: (load_[k], k))
        load_[i] += weight(g)
        for x in g:
            shard_of[x] = i
    return shard_of, load_


def main(argv):
    if len(argv) >= 4 and argv[1] == "--list":
        n, path, files = int(argv[2]), argv[3], argv[4:]
        i = None
    elif len(argv) >= 3 and "/" in argv[1]:
        i, n = (int(x) for x in argv[1].split("/", 1))
        path, files = argv[2], argv[3:]
        if not 1 <= i <= n:
            sys.exit(f"e2e-shard: shard {i}/{n} out of range")
    else:
        sys.exit(__doc__)
    names = [os.path.basename(f) for f in files]
    weights, every, ties = load(path)
    shard_of, loads = split(n, weights, every, ties, names)
    pick = lambda k: [x for x in names if x in every or shard_of.get(x) == k]
    if i is None:
        for k in range(n):
            print(f"shard {k + 1}/{n}: about {loads[k] // 60} min of sections: {' '.join(pick(k))}")
    else:
        print(" ".join(pick(i - 1)))


if __name__ == "__main__":
    main(sys.argv)
