"""The native wrapper preserves explicit models and forwards required aliases."""

import unittest

from scripts.acceptance.native.tests.wrapper import WrapperFixture


class AcceptanceModelForwardingTests(WrapperFixture):
    def test_ccr_and_opencode_environment_models_are_forwarded(self):
        for provider, key in (("ccr:print", "CCR_LIVE_MODEL"),
                              ("opencode:run", "OPENCODE_LIVE_MODEL")):
            with self.subTest(provider=provider):
                argv = self.invoke(provider, key)
                self.assertEqual(argv[-2:], ["--model", "gateway/exact-alias"])

    def test_explicit_model_always_wins(self):
        for options in (("--model", "requested"), ("--model=requested",)):
            with self.subTest(options=options):
                argv = self.invoke("ccr:print", "CCR_LIVE_MODEL", *options)
                self.assertNotIn("gateway/exact-alias", argv)
                self.assertEqual(argv[-len(options):], list(options))


if __name__ == "__main__":
    unittest.main()
