"""Fake GitHub CLI serving controlled release, tag and asset responses."""

from __future__ import annotations


_FAKE_GH = r'''#!{python}
import hashlib, json, os, sys
argv = sys.argv[1:]
state_path = os.environ["FIXTURE_STATE"]
with open(state_path) as source:
    state = json.load(source)
repo = state["repo"]
log = {"argv": argv, "cwd": os.getcwd()}

def finish(reply, code=0):
    with open(os.environ["FIXTURE_LOG"], "a") as sink:
        sink.write(json.dumps(log) + "\n")
    with open(state_path + ".new", "w") as sink:
        json.dump(state, sink)
    os.replace(state_path + ".new", state_path)
    if reply is not None:
        sys.stdout.write(reply if isinstance(reply, str) else json.dumps(reply))
    sys.exit(code)

def release(tag):
    return next((row for row in state["releases"] if row["tag_name"] == tag), None)

def lookup(value, path):
    for key in path.strip(".").split("."):
        value = value[key]
    return value

def tag_refs(prefix):
    rows = [{"ref": ref, "object": target} for ref, target in sorted(state["refs"].items())
            if ref.startswith(prefix)]
    return rows + state["extra_tag_refs"]

def asset_page(row, page):
    fill = state["asset_fill"]
    if fill:
        return [{"id": 100000 + page * 100 + n, "name": "extra-%d-%d" % (page, n), "size": 1,
                 "state": "uploaded", "digest": "sha256:" + "0" * 64} for n in range(100)]
    override = state["asset_pages"].get(str(page))
    return override if override is not None else row["assets"][(page - 1) * 100:page * 100]

def get(endpoint):
    path, _, query = endpoint.partition("?")
    params = dict(item.split("=") for item in query.split("&")) if query else {}
    base = "repos/" + repo + "/"
    if path == base + "releases/latest":
        row = next((row for row in state["releases"] if row["id"] == state["latest"]), None)
        return None if row is None else {key: value for key, value in row.items() if key != "assets"}
    if path == base + "releases":
        page = int(params["page"])
        if state["release_fill"] and state["releases"]:
            return [{"id": 900000 + page * 100 + n, "tag_name": "other-%d-%d" % (page, n)} for n in range(30)]
        listed = [row for row in state["releases"] if row["id"] not in state["unlisted"]]
        return listed[(page - 1) * 30:page * 30]
    if path.startswith(base + "releases/") and path.endswith("/assets"):
        release_id = int(path.split("/")[-2])
        row = next(row for row in state["releases"] if row["id"] == release_id)
        return asset_page(row, int(params["page"]))
    if path.startswith(base + "releases/") and path[len(base + "releases/"):].isdigit():
        release_id = int(path[len(base + "releases/"):])
        row = next((row for row in state["releases"] if row["id"] == release_id), None)
        return None if row is None else {key: value for key, value in row.items() if key != "assets"}
    if path.startswith(base + "git/matching-refs/"):
        return tag_refs("refs/" + path[len(base + "git/matching-refs/"):])
    if path.startswith(base + "git/ref/"):
        ref = "refs/" + path[len(base + "git/ref/"):]
        target = state["refs"].get(ref)
        return None if target is None else {"ref": ref, "object": target}
    if path.startswith(base + "git/tags/"):
        target = state["tag_objects"].get(path.rsplit("/", 1)[1])
        return None if target is None else {"object": target}
    return None

def write(method, endpoint, body):
    base = "repos/" + repo + "/"
    if method == "POST" and endpoint == base + "releases/generate-notes":
        notes = state["notes"]
        return None if notes is None else {"name": body["tag_name"], "body": notes}
    if method == "POST" and endpoint == base + "releases":
        state["next_id"] += 1
        row = {"id": state["next_id"], "assets": [], **body}
        state["releases"].append(row)
        return rewritten(row)
    if method == "POST" and endpoint == base + "git/refs":
        if body["ref"] in state["refs"]:
            return None
        state["refs"][body["ref"]] = {"type": "commit", "sha": body["sha"]}
        return {"ref": body["ref"], "object": state["refs"][body["ref"]]}
    if method == "PATCH" and endpoint.startswith(base + "releases/"):
        row = next(row for row in state["releases"] if row["id"] == int(endpoint.rsplit("/", 1)[1]))
        row.update(body)
        if body.get("make_latest") == "true":
            state["latest"] = row["id"]
        return rewritten(row)
    return None

def rewritten(row):
    reply = {key: value for key, value in row.items() if key != "assets"}
    if state["rewrite_body"] is not None:
        row["body"], state["rewrite_body"] = state["rewrite_body"], None
    return reply

def upload(tag, names):
    row = release(tag)
    if row is None or "--clobber" in argv:
        return None
    for name in names:
        if any(asset["name"] == name for asset in row["assets"]):
            return None
        with open(name, "rb") as source:
            data = source.read()
        state["next_id"] += 1
        row["assets"].append({"id": state["next_id"], "name": os.path.basename(name), "size": len(data),
                              "state": "uploaded", "digest": "sha256:" + hashlib.sha256(data).hexdigest()})
    return ""

if argv[0] == "release":
    key = "UPLOAD " + argv[2]
    act = lambda: upload(argv[2], argv[3:argv.index("--repo")])
    jq = None
else:
    method = argv[argv.index("--method") + 1] if "--method" in argv else "GET"
    endpoint = argv[7] if "--method" in argv else argv[1]
    key = method + " " + endpoint
    jq = argv[argv.index("--jq") + 1] if "--jq" in argv else None
    if "--input" in argv:
        with open(argv[argv.index("--input") + 1]) as source:
            log["body"] = json.load(source)
        act = lambda: write(method, endpoint, log["body"])
    else:
        act = lambda: get(endpoint)
log["key"] = key
fault = next((item for item in state["faults"]
              if key.startswith(item["key"]) and key[len(item["key"]):][:1] != "/"), None)
if fault is not None:
    state["faults"].remove(fault)
    if fault["apply"]:
        act()
    finish(fault["output"], fault["exit"])
reply = act()
if reply is None:
    finish('{"message":"Not Found","status":"404"}', 1)
if jq is not None:
    reply = "\t".join(str(lookup(reply, part)) for part in jq.split(' + "\\t" + ')) + "\n"
finish(reply)
'''
