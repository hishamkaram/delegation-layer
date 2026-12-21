import assert from "node:assert/strict";
import { cp, readFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { repositoryRoot } from "../fixture/paths.mjs";

export async function testHooks({ config, helper, runChild, success }) {
  const source = join(repositoryRoot, "skills/agent-integration");
  const rule = JSON.parse(await readFile(join(source, "references/routing-rule.json"), "utf8"));
  const entry = join(dirname(dirname(helper)), "SKILL.md");
  assert.equal(await readFile(entry, "utf8"), await readFile(join(source, "SKILL.md"), "utf8"));
  for (const event of ["SessionStart", "SubagentStart"]) {
    const command = config.hooks[event].at(-1).hooks[0].command;
    const hook = runChild("/bin/sh", ["-c", command], { encoding: "utf8", env: { PATH: "/usr/bin:/bin" }, input: "{}" });
    success(hook);
    const output = JSON.parse(hook.stdout).hookSpecificOutput;
    assert.equal(output.hookEventName, event);
    const noRecruit = "You are a native subagent: do not discover Teams or recruit unless your assignment explicitly authorizes work allocation.";
    if (event === "SubagentStart") assert.ok(output.additionalContext.includes(noRecruit));
    else assert.ok(!output.additionalContext.includes(noRecruit));
    assert.match(output.additionalContext, /^When a rule below calls for agent-integration and its complete text is missing, use the native Skill loader when available/);
    assert.ok(output.additionalContext.includes("Before interpreting an existing Delegate task"));
    assert.ok(output.additionalContext.includes("including after compaction"));
    assert.ok(output.additionalContext.endsWith(rule), `${event} must deliver the complete shared rule`);
    assert.ok(output.additionalContext.includes("in one read, never an excerpt."));
    assert.ok(output.additionalContext.includes("before deciding whether to keep or assign substantive"));
    assert.ok(output.additionalContext.includes("Agents working from bounded briefs or assignments skip discovery unless explicitly authorized to allocate work."));
    assert.match(output.additionalContext, /external agent/);
    assert.ok(output.additionalContext.includes(entry));
  }
}

export async function testUnusualHookPath({ helper, root, runChild, success }) {
  const unusualSkill = join(root, "skill \"quoted\" \\ tab\tline\n雪");
  await cp(dirname(dirname(helper)), unusualSkill, { recursive: true });
  for (const event of ["SessionStart", "SubagentStart"]) {
    const hook = success(runChild("/bin/sh", [join(unusualSkill, "scripts/delegate-routing-context.sh"), event], {
      encoding: "utf8", env: { PATH: "/usr/bin:/bin" }, input: "{}",
    }));
    const context = JSON.parse(hook.stdout).hookSpecificOutput.additionalContext;
    assert.ok(context.includes(join(unusualSkill, "SKILL.md")), "hook must preserve the exact skill path");
    assert.match(context, /external agent/);
  }
}
