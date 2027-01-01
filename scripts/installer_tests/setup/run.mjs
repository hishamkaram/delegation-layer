import { mkdtemp, realpath, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { setupFixtures } from "./fixture.mjs";
import { testArguments } from "./arguments.mjs";
import { testInteraction } from "./interaction.mjs";
import { testReady, testRejected } from "./readiness.mjs";
import { testRecipe } from "./recipe.mjs";
import { testCompletion } from "./completion.mjs";
import { testFailureDetails } from "./failure.mjs";
import { testCliInstallation } from "./installation.mjs";
import { testCliSelection } from "./selection.mjs";
import { testWriteConflicts } from "./conflicts.mjs";
import { testOverflow } from "./drain.mjs";

const root = await realpath(await mkdtemp(join(tmpdir(), "delegate-setup-test-")));
try {
  const fixture = setupFixtures(root);
  testArguments(root);
  await testInteraction(fixture);
  await testReady(fixture);
  await testRecipe(fixture);
  await testCompletion(fixture, root);
  await testFailureDetails(fixture, root);
  await testCliInstallation(fixture);
  await testCliSelection(fixture, root);
  await testRejected(fixture, root);
  await testWriteConflicts(fixture);
  await testOverflow(fixture);
  console.log("Guided setup behavior checks passed.");
} finally {
  await rm(root, { recursive: true, force: true });
}
