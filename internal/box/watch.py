# Runs in the box: watch.py FOLDER SECONDS
# Follows Claude Code's session logs and prints one JSON line per event:
#   goal     a goal was set
#   met      the goal was met
#   working  Claude has begun to work
#   idle     the user has interrupted Claude
#   stopped  Claude has finished or failed, and nothing happened for SECONDS
#   usage    tokens per hour (UTC), whenever they have changed
#   alive    nothing new; makes a broken connection end this program
import glob, json, os, subprocess, sys, time

folder, patience = sys.argv[1], float(sys.argv[2])
offsets = {}


def emit(event, **more):
    print(json.dumps({"event": event, **more}), flush=True)


def new_entries():
    # Subagents and other folders only matter for the usage.
    for path in sorted(glob.glob(os.path.dirname(folder) + "/**/*.jsonl", recursive=True)):
        with open(path, "rb") as log:
            log.seek(offsets.get(path, 0))
            data = log.read()
        data = data[: data.rfind(b"\n") + 1]  # the last line may be incomplete
        offsets[path] = offsets.get(path, 0) + len(data)
        for line in data.splitlines():
            try:
                yield json.loads(line), os.path.dirname(path) == folder
            except ValueError:
                pass


counted = {}  # message ID: (hour, tokens)


def count(entry):
    """Each message is logged several times, so the highest number counts."""
    message = entry.get("message") or {}
    usage, key = message.get("usage"), message.get("id")
    if entry.get("type") != "assistant" or not usage or not key:
        return False
    tokens = round(
        (usage.get("input_tokens") or 0)
        + (usage.get("cache_creation_input_tokens") or 0)
        + (usage.get("cache_read_input_tokens") or 0) / 10
        + (usage.get("output_tokens") or 0)
    )
    hour, before = counted.get(key, (entry.get("timestamp", "")[:13], 0))
    counted[key] = (hour, max(before, tokens))
    return tokens > before


def usage_per_hour():
    hours = {}
    for hour, tokens in counted.values():
        hours[hour] = hours.get(hour, 0) + tokens
    return hours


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


finished = reported = failed = working = False
text = ""
changed = spoke = time.monotonic()
more_usage = False
old = True  # the first round reads what happened before
while True:
    for entry, is_main in new_entries():
        more_usage = count(entry) or more_usage
        if entry.get("isSidechain") or not is_main:
            continue
        changed = time.monotonic()
        note = entry.get("attachment") or {}
        kind = entry.get("type")
        if note.get("type") == "goal_status":
            if not note.get("sentinel"):
                if note.get("met"):
                    emit("met", old=old, goal=note.get("condition", ""), text=note.get("reason", "")[:1000])
                    reported, working = True, False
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
            finished = reported = text_of(entry).startswith("[Request interrupted by user")
            if finished and working:
                working = False
                emit("idle")
        if kind in ("assistant", "user") and not finished and not working and not old:
            working = True
            emit("working")
    if old:
        reported, old = True, False
    now = time.monotonic()
    if more_usage:
        emit("usage", usage=usage_per_hour())
        more_usage, spoke = False, now
    if finished and not reported and now - changed >= patience:
        reported, working = True, False
        emit("stopped", failed=failed, text=text, watched=someone_watches())
        spoke = now
    if now - spoke >= 5:
        emit("alive")
        spoke = now
    time.sleep(min(1, patience / 4))
