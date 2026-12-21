"""Controlled npm command responses for registry delivery."""

from __future__ import annotations


_FAKE_NPM = r'''#!{python}
import base64, hashlib, json, os, sys
argv = sys.argv[1:]
state_path = os.environ["FIXTURE_STATE"]
with open(state_path) as source:
    state = json.load(source)
log = {"argv": argv, "cwd": os.getcwd(), "token_variable": "NODE_AUTH_TOKEN" in os.environ}

def finish(reply, code=0):
    with open(os.environ["FIXTURE_LOG"], "a") as sink:
        sink.write(json.dumps(log) + "\n")
    with open(state_path + ".new", "w") as sink:
        json.dump(state, sink)
    os.replace(state_path + ".new", state_path)
    if reply is not None:
        sys.stdout.write(reply)
    sys.exit(code)

def metadata(version):
    package = state["packages"][version]
    row = {"name": "delegation-layer", "version": version,
           "dist": {"integrity": package["integrity"], "shasum": package["shasum"],
                    "tarball": "https://registry.npmjs.org/delegation-layer/-/delegation-layer-%s.tgz" % version}}
    if "gitHead" in package:
        row["gitHead"] = package["gitHead"]
    return json.dumps([row])

def publish():
    with open(argv[1], "rb") as source:
        data = source.read()
    log["published_sha256"] = hashlib.sha256(data).hexdigest()
    version = state["publish_version"]
    state["versions"].append(version)
    state["packages"][version] = state["publish_override"] or {
        "integrity": "sha512-" + base64.b64encode(hashlib.sha512(data).digest()).decode(),
        "shasum": hashlib.sha1(data).hexdigest(), "gitHead": None}
    state["latest"] = version
    return ""

def listing():
    if state["hide_listings"] and state["publish_version"] in state["versions"]:
        state["hide_listings"] -= 1
        return json.dumps([item for item in state["versions"] if item != state["publish_version"]])
    return json.dumps(state["versions"])

def latest():
    if state["stale_latest"] and state["latest"] == state["publish_version"]:
        state["stale_latest"] -= 1
        return json.dumps(state["stale_value"])
    return json.dumps(state["latest"])

if argv[-2:] != ["--registry", "https://registry.npmjs.org/"]:
    finish(None, 2)
body = argv[:-2]
if body[0] == "publish":
    key, act = "publish", publish
elif body[:3] == ["view", "delegation-layer", "versions"]:
    key, act = "versions", lambda: listing()
elif body[:3] == ["view", "delegation-layer", "dist-tags.latest"]:
    key, act = "latest", lambda: latest()
elif body[0] == "view" and body[1].startswith("delegation-layer@"):
    version = body[1].split("@", 1)[1]
    key = "metadata"
    act = lambda: metadata(version) if version in state["packages"] else None
else:
    finish(None, 2)
log["key"] = key
fault = next((item for item in state["faults"] if item["key"] == key), None)
if fault is not None and fault["after"]:
    fault["after"] -= 1
    fault = None
if fault is not None:
    state["faults"].remove(fault)
    if fault["apply"]:
        act()
    finish(fault["output"], fault["exit"])
reply = act()
if reply is None:
    finish('{"error":{"code":"E404","summary":"Not Found"}}', 1)
finish(reply)
'''
