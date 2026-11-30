"""Prepare matched audio samples; invalid model outputs are retained only in raw evidence."""
import json
from pathlib import Path
from voice_acting import SCRIPTS, plain, legal

samples = []
def add(name, text, tagged=False):
    samples.append(dict(name=name, text=text, tagged=tagged))

for id_, cue, text, human in SCRIPTS:
    assert legal(human) and plain(human) == text
    add("control_" + id_ + "_plain", text)
    add("control_" + id_ + "_human", human, True)
# Limit the first listening batch to three matched scripts per model.
for path in sorted(Path("acting-artifacts").glob("*/acting-results.jsonl")):
    model = path.parent.name.removeprefix("acting-")
    for line in path.read_text(encoding="utf-8").splitlines():
        row = json.loads(line)
        if not row.get("valid"):
            continue
        if row["arm"] == "C_director" and row["id"] == "victory_cost":
            add(model + "_director_plain", row["source"])
            add(model + "_director_tagged", row["tagged"], True)
        elif row["arm"] != "C_director" and row["id"] in ("victory", "story", "comfort"):
            add(model + "_" + row["id"] + "_" + row["arm"], row["tagged"], True)
Path("acting-audio").mkdir(exist_ok=True)
Path("acting-audio/manifest.json").write_text(json.dumps(samples, ensure_ascii=False, indent=2), encoding="utf-8")
print(f"prepared {len(samples)} audio samples")
