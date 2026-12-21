import { mkdir } from "node:fs/promises";
import { basename, join } from "node:path";
import { inspectSkill } from "./inspect.mjs";
import { copySkillTree } from "./tree.mjs";

export async function installSkill({ sourceDirectory, target, force, report }) {
  const { files, matches } = await inspectSkill({ sourceDirectory, target, force });
  if (matches) {
    report(`Skill already installed: ${join(target, "SKILL.md")}`);
    return;
  }
  await mkdir(target, { recursive: true });
  await copySkillTree(sourceDirectory, target, files, force);
  report(`Installed ${basename(sourceDirectory)} skill: ${join(target, "SKILL.md")}`);
}
