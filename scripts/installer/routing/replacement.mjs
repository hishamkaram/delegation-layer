import { dirname } from "node:path";
import { combinedFailure } from "./failure.mjs";

async function writeAndClose(file, contents) {
  const failures = [];
  try {
    await file.writeFile(contents);
    await file.sync();
  } catch (error) {
    failures.push(error);
  }
  try {
    await file.close();
  } catch (error) {
    failures.push(error);
  }
  if (failures.length) throw combinedFailure(failures);
}

async function cleanupReplacement(lock, ownedStage, lockPath, operations) {
  const failures = [];
  if (ownedStage !== null) {
    try {
      await operations.unlink(ownedStage);
    } catch (error) {
      if (!(error && typeof error === "object" && "code" in error && error.code === "ENOENT")) failures.push(error);
    }
  }
  try {
    await lock.close();
  } catch (error) {
    failures.push(error);
  }
  try {
    await operations.unlink(lockPath);
  } catch (error) {
    failures.push(error);
  }
  return failures;
}

export async function replaceRoutingConfig(plan, before, after, operations, onCommitted) {
  await operations.assertNoSymlinkComponents(plan.path);
  await operations.mkdir(dirname(plan.path), { recursive: true });
  const lockPath = plan.path + ".delegation-layer.lock";
  let lock;
  try {
    lock = await operations.open(lockPath, "wx", 0o600);
  } catch (error) {
    if (error && typeof error === "object" && "code" in error && error.code === "EEXIST") {
      throw new Error(`routing configuration is locked: ${lockPath}; verify no other installer is running before removing a stale lock`, { cause: error });
    }
    throw error;
  }
  const suffix = `${process.pid}-${Date.now()}-${Math.random().toString(16).slice(2)}`;
  let ownedStage = null;
  const failures = [];
  try {
    const stat = await operations.existingPath(plan.path);
    if (stat && (!stat.isFile() || stat.isSymbolicLink())) {
      throw new Error(`routing configuration changed during installation: ${plan.path}`);
    }
    const current = stat ? await operations.readFile(plan.path, "utf8") : null;
    if (current !== before) throw new Error(`routing configuration changed during installation; retry: ${plan.path}`);
    if (before !== null) {
      const backup = await operations.open(plan.path + `.delegation-layer-backup-${suffix}`, "wx", 0o600);
      await writeAndClose(backup, before);
    }
    if (after === null) {
      await operations.unlink(plan.path);
    } else {
      const temporary = plan.path + `.delegation-layer-stage-${suffix}`;
      const staged = await operations.open(temporary, "wx", plan.mode);
      ownedStage = temporary;
      await writeAndClose(staged, after);
      await operations.rename(temporary, plan.path);
      ownedStage = null;
    }
    onCommitted?.();
  } catch (error) {
    failures.push(error);
  }
  failures.push(...await cleanupReplacement(lock, ownedStage, lockPath, operations));
  if (failures.length) throw combinedFailure(failures);
}
