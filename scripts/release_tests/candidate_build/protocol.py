"""Expected source, setup and publication restrictions of distribution jobs."""


SOURCE_COMMIT = "${{ github.event.pull_request.head.sha || github.sha }}"


UPLOAD_ACTION = "actions/upload-artifact@ea165f8d65b6e75b540449e92b4886f43607fa02"


EXISTING_JOBS = ("skill-package-linux", "skill-package-macos", "gate-linux", "gate-macos")


SETUP_ACTIONS = ("actions/checkout@fbc6f3992d24b796d5a048ff273f7fcc4a7b6c09",
                 "actions/setup-python@ece7cb06caefa5fff74198d8649806c4678c61a1",
                 "actions/setup-node@49933ea5288caeca8642d1e84afbd3f7d6820020")


FORBIDDEN = ("git tag", "git push", "gh release", "gh api", "npm publish", "attest", "id-token",
             "secrets.", "GITHUB_TOKEN", "contents: write", "--snapshot", "--skip=validate")
