"""Keep the reason a released upgrade failed beside its receipt."""

from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from scripts.acceptance.private_cli.scheduler.releases import RELEASES
from scripts.acceptance.private_cli.scheduler.upgrade import run
from scripts.acceptance.private_cli.scheduler.upgrade.arguments import UpgradeArguments


class UpgradeFailureRecordTests(unittest.TestCase):
    def test_grouped_failure_keeps_every_inner_reason(self):
        inner = RuntimeError("unexpected exit 1")
        inner.add_note("scheduler host stderr ends with: controlled cause")
        failure = BaseExceptionGroup("scheduler host stop or exact Wait failed", [inner])
        with tempfile.TemporaryDirectory() as directory:
            output = Path(directory)
            args = UpgradeArguments(output, output / "pueue", output / "pueued", output)
            with (patch.object(run, "prepare_fixture", side_effect=failure),
                  patch.object(run, "AcceptanceReceipt"), patch.object(run, "finish_case") as finish):
                run.run_release(args, output, RELEASES[0])
            record = (output / RELEASES[0].version / "failure.txt").read_text()
        self.assertIs(finish.call_args.kwargs["failure"], failure)
        for reason in (str(failure.message), "RuntimeError: unexpected exit 1", "controlled cause"):
            self.assertIn(reason, record)

    def test_failure_found_only_while_closing_is_kept_beside_the_first(self):
        first = RuntimeError("scenario cause")
        closing = RuntimeError("fixture retained")
        closing.__cause__ = BaseExceptionGroup("scheduler case and closure failed", [first, RuntimeError("stop cause")])
        for raised, repeats in ((closing, 2), (first, 1)):
            with self.subTest(raised=str(raised)), tempfile.TemporaryDirectory() as directory:
                output = Path(directory)
                args = UpgradeArguments(output, output / "pueue", output / "pueued", output)
                with (patch.object(run, "prepare_fixture", side_effect=first), patch.object(run, "AcceptanceReceipt"),
                      patch.object(run, "finish_case", side_effect=raised), self.assertRaises(RuntimeError) as caught):
                    run.run_release(args, output, RELEASES[0])
                record = (output / RELEASES[0].version / "failure.txt").read_text()
                self.assertIs(caught.exception, raised)
                self.assertEqual(record.count("RuntimeError: scenario cause"), repeats)
                self.assertEqual("RuntimeError: stop cause" in record, raised is closing)


if __name__ == "__main__":
    unittest.main()
