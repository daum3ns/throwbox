# Runs in the box: watch.py FOLDER SECONDS
# Follows Claude Code's session logs and prints one JSON line per event:
#   goal     a goal was set
#   met      the goal was met
#   stopped  Claude has finished or failed, and nothing happened for SECONDS
#   alive    nothing new; makes a broken connection end this program
import glob, json, subprocess, sys, time

folder, patience = sys.argv[1], float(sys.argv[2])
offsets = {}


def emit(event, **more):
    print(json.dumps({"event": event, **more}), flush=True)


def new_entries():
    for path in sorted(glob.glob(folder + "/*.jsonl")):
        with open(path, "rb") as log:
            log.seek(offsets.get(path, 0))
            data = log.read()
        data = data[: data.rfind(b"\n") + 1]  # the last line may be incomplete
        offsets[path] = offsets.get(path, 0) + len(data)
        for line in data.splitlines():
            try:
                yield json.loads(line)
            except ValueError:
                pass


def text_of(entry):
    content = entry.get("message", {}).get("content")
    if isinstance(content, str):
        return content
    return " ".join(c.get("text", "") for c in content or [] if isinstance(c, dict))[:1000]


def someone_watches():
    try:
        result = subprocess.run(["tmux", "list-clients", "-t", "claude"], capture_output=True)
    except OSError:  # no tmux
        return False
    return bool(result.stdout.strip())


finished = reported = failed = False
text = ""
changed = spoke = time.monotonic()
old = True  # the first round reads what happened before
while True:
    for entry in new_entries():
        if entry.get("isSidechain"):
            continue
        changed = time.monotonic()
        note = entry.get("attachment") or {}
        kind = entry.get("type")
        if note.get("type") == "goal_status":
            if not note.get("sentinel"):
                if note.get("met"):
                    emit("met", old=old, goal=note.get("condition", ""), text=note.get("reason", "")[:1000])
                    reported = True
            elif not note.get("met"):
                emit("goal", old=old, goal=note.get("condition", ""))
            # "met" with "sentinel" only means that the goal was cleared, for
            # example after an error.
        elif kind == "assistant":
            failed = bool(entry.get("isApiErrorMessage"))
            finished = failed or entry.get("message", {}).get("stop_reason") not in (None, "tool_use", "pause_turn")
            text = text_of(entry)
            reported = False
        elif kind == "user":
            finished = reported = False
    if old:
        reported, old = True, False
    now = time.monotonic()
    if finished and not reported and now - changed >= patience:
        reported = True
        emit("stopped", failed=failed, text=text, watched=someone_watches())
        spoke = now
    if now - spoke >= 5:
        emit("alive")
        spoke = now
    time.sleep(min(1, patience / 4))
