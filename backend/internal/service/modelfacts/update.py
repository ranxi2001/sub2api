#!/usr/bin/env python3
"""Rebuild benchmarks.json from a newapi-model-kb models.json.

    python3 update.py path/to/models.json

Source: https://github.com/shirosoralumie648/newapi-model-kb (CC BY 4.0).
Scores and speeds were collected from Artificial Analysis, which must be
credited wherever they are shown. Prices, price or speed tiers and the written
comments are left out: a site sets its own prices, and the first-token times of
that file include minutes of thinking at the highest effort.
"""
import json
import re
import sys
from collections import defaultdict
from pathlib import Path

EFFORTS = ("non-reasoning", "minimal", "low", "medium", "high", "xhigh", "max")
STRENGTHS = ("coding", "agent", "writing", "chinese", "multilingual")


def context_window(entry):
    """OpenAI's 272K and 922K are what 128K of output leaves of the window."""
    tokens = entry["context_tokens"]
    if entry["vendor"] == "OpenAI" and tokens in (272_000, 922_000):
        return tokens + 128_000
    return tokens


def slug(text):
    return re.sub(r"[^a-z0-9]+", "-", text.lower()).strip("-")


def split_effort(model_id):
    for effort in EFFORTS:
        if model_id.endswith("-" + effort) and (effort != "high" or not model_id.endswith("-xhigh")):
            return model_id[: -len(effort) - 1], effort
    return model_id, ""


def named_effort(name):
    """The effort in a title such as "Claude Opus 5.5 (Max, Default Fallback)"."""
    for part in re.findall(r"\(([^)]*)\)", name):
        first = slug(part.split(",")[0])
        if first in EFFORTS:
            return first
    return ""


def main():
    source = json.loads(Path(sys.argv[1]).read_text(encoding="utf-8"))
    entries = {m["id"]: m for m in source["models"]}
    groups = defaultdict(list)
    for m in source["models"]:
        base, effort = split_effort(m["id"])
        aliases = {slug(a) for a in m["aliases"]}
        if effort and (base in entries or base in aliases):
            groups[base].append((effort, m))
        else:
            groups[m["id"]].append((named_effort(m["name"]), m))

    owners = defaultdict(set)
    for base, members in groups.items():
        for _, m in members:
            for alias in map(slug, m["aliases"]):
                owners[alias].add(base)

    lines = []
    for base in sorted(groups):
        # The entry under the plain ID describes the model; variants add scores.
        members = sorted(groups[base], key=lambda item: (item[1]["id"] != base, item[1]["id"]))
        main_entry = members[0][1]
        scores, seen = [], set()
        for effort, m in members:
            quality, speed = m.get("quality", {}), m.get("speed", {})
            score = {
                "effort": effort,
                "intelligence": quality.get("aa_intelligence_index"),
                "coding": quality.get("aa_coding_index"),
                "agentic": quality.get("aa_agentic_index"),
                "tokens_per_second": speed.get("median_tokens_per_s"),
            }
            score = {k: v for k, v in score.items() if v not in (None, "")}
            if effort not in seen and set(score) - {"effort"}:
                seen.add(effort)
                scores.append(score)
        order = {e: i for i, e in enumerate(EFFORTS)}
        scores.sort(key=lambda s: order.get(s.get("effort", ""), -1))
        variants = {m["id"] for _, m in members}
        aliases = {slug(a) for _, m in members for a in m["aliases"]}
        aliases = {a for a in aliases if a != base and a not in variants and owners[a] == {base}
                   and not re.search(r"-(" + "|".join(EFFORTS) + r"|reasoning|fallback)$", a)}
        entry = {
            "id": base,
            "vendor": main_entry["creator"],
            "aliases": sorted(aliases),
            "context_tokens": context_window(main_entry),
            "input": main_entry["modalities"]["in"],
            "output": main_entry["modalities"]["out"],
            "strengths": [s for s in STRENGTHS if s in main_entry.get("strengths", [])],
            "open_weights": main_entry["open_weights"],
            "scores": scores,
        }
        entry = {k: v for k, v in entry.items() if v not in (None, [], False)}
        lines.append(json.dumps(entry, ensure_ascii=False, separators=(",", ":")))

    header = {
        "source": "Artificial Analysis",
        "url": "https://artificialanalysis.ai",
        "collection": "https://github.com/shirosoralumie648/newapi-model-kb",
        "license": "CC BY 4.0",
        "index_version": str(source["aa_intelligence_index_version"]),
        "updated": source["updated"],
    }
    body = json.dumps(header, ensure_ascii=False)[:-1] + ', "models": [\n' + ",\n".join(lines) + "\n]}\n"
    Path(__file__).with_name("benchmarks.json").write_text(body, encoding="utf-8")
    print(f"{len(source['models'])} entries, {len(lines)} models, {len(body)} bytes")


if __name__ == "__main__":
    main()
