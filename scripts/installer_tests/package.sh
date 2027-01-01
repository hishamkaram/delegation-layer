#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/../.." && pwd)"
NODE_BINARY="${NODE_BINARY:-node}"
TMP_DIR="$(mktemp -d)"
TMP_DIR="$(cd "${TMP_DIR}" && pwd -P)"
trap 'rm -rf "${TMP_DIR}"' EXIT

if ! command -v npm >/dev/null 2>&1; then
    echo "ERROR: npm is required for the agent skill package check." >&2
    exit 1
fi
if ! command -v "${NODE_BINARY}" >/dev/null 2>&1; then
    echo "ERROR: NODE_BINARY must name an executable Node.js runtime." >&2
    exit 1
fi

npm pack --ignore-scripts --pack-destination "${TMP_DIR}" >/dev/null
PACKAGE_TARBALL="$(find "${TMP_DIR}" -maxdepth 1 -type f -name '*.tgz' -print -quit)"
if [[ -z "${PACKAGE_TARBALL}" ]]; then
    echo "ERROR: npm pack did not produce a package archive." >&2
    exit 1
fi

if ! tar -tzf "${PACKAGE_TARBALL}" | grep -Fx 'package/skills/agent-integration/SKILL.md' >/dev/null; then
    echo "ERROR: package archive does not contain the canonical agent skill." >&2
    exit 1
fi
for upgrade_file in SKILL.md references/workflow.md; do
    if ! tar -tzf "${PACKAGE_TARBALL}" | grep -Fx "package/skills/delegate-upgrade/${upgrade_file}" >/dev/null; then
        echo "ERROR: package archive does not contain upgrade skill/${upgrade_file}." >&2
        exit 1
    fi
done
cmp "${REPO_ROOT}/skills/delegate-upgrade/references/workflow.md" "${REPO_ROOT}/skills/agent-integration/references/delegate-upgrade.md"
for skill_file in references/interaction.md references/command-reference.md references/team-selection.md references/result-handling.md references/continuation.md examples/read-only-task.md examples/workspace-write-task.md examples/json-results.md evals/evals.json; do
    if ! tar -tzf "${PACKAGE_TARBALL}" | grep -Fx "package/skills/agent-integration/${skill_file}" >/dev/null; then
        echo "ERROR: package archive does not contain skill/${skill_file}." >&2
        exit 1
    fi
done
if ! tar -tzf "${PACKAGE_TARBALL}" | grep -Fx 'package/install.sh' >/dev/null; then
    echo "ERROR: package archive does not contain the CLI installer." >&2
    exit 1
fi
for plugin_file in \
    plugins/delegation-layer/.codex-plugin/plugin.json \
    plugins/delegation-layer/.claude-plugin/plugin.json \
    plugins/delegation-layer/hooks/hooks.json \
    plugins/delegation-layer/scripts/ensure-delegate.sh \
    plugins/delegation-layer/scripts/install-cli.sh; do
    if ! tar -tzf "${PACKAGE_TARBALL}" | grep -Fx "package/${plugin_file}" >/dev/null; then
        echo "ERROR: package archive does not contain ${plugin_file}." >&2
        exit 1
    fi
done
if ! tar -tzf "${PACKAGE_TARBALL}" | grep -Fx 'package/docs/assets/delegation-layer-hero.jpg' >/dev/null; then
    echo "ERROR: package archive does not contain the README hero asset." >&2
    exit 1
fi

INSTALL_ROOT="${TMP_DIR}/install"
npm install --ignore-scripts --no-save --prefix "${INSTALL_ROOT}" "${PACKAGE_TARBALL}" >/dev/null
INSTALLER="${INSTALL_ROOT}/node_modules/.bin/delegation-layer"
TARGET="${TMP_DIR}/installed/agent-integration"
"${NODE_BINARY}" "${INSTALLER}" --target "${TARGET}"
cmp "${REPO_ROOT}/skills/agent-integration/SKILL.md" "${TARGET}/SKILL.md"
"${NODE_BINARY}" "${INSTALLER}" --target "${TARGET}"
"${NODE_BINARY}" "${INSTALLER}" install-cli --help >/dev/null
"${NODE_BINARY}" "${REPO_ROOT}/scripts/installer_tests/skill/run.mjs" "${INSTALLER}"
"${NODE_BINARY}" "${REPO_ROOT}/scripts/installer_tests/registration/run.mjs" "${INSTALLER}"
"${NODE_BINARY}" "${REPO_ROOT}/scripts/installer_tests/routing/run.mjs" "${INSTALLER}"
"${NODE_BINARY}" "${REPO_ROOT}/scripts/installer_tests/setup/run.mjs" "${INSTALLER}"
"${NODE_BINARY}" "${REPO_ROOT}/scripts/installer_tests/shellpath/run.mjs" "${INSTALLER}"
"${NODE_BINARY}" "${REPO_ROOT}/scripts/installer_tests/publication/run.mjs" "${INSTALLER}"
"${NODE_BINARY}" "${REPO_ROOT}/scripts/installer_tests/publication/launcher.mjs" "${PACKAGE_TARBALL}"

echo "Agent skill package check passed: ${PACKAGE_TARBALL}"
