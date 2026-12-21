"""Run and finalize one controlled routing attempt."""

from pathlib import Path
import os
import shutil
import tempfile
import scripts.acceptance.skill_routing.upgrade as upgrade_fixture
import scripts.acceptance.skill_routing.candidate_context as candidate_context
from scripts.acceptance.skill_routing.firstfetch import inventory as fetch_inventory
from scripts.acceptance.skill_routing.firstfetch import observation as fetch_observation
from scripts.acceptance.skill_routing.firstfetch import receipt as fetch_receipt
from scripts.acceptance.skill_routing import transcript as run_evidence
import scripts.acceptance.skill_routing.plugin_startup as plugin_startup
from scripts.acceptance.directories.operations import DirectoryOwner
from scripts.acceptance.skill_routing.backend import _prepare_routing_fixture
from scripts.acceptance.skill_routing.diagnosis import diagnosis_arguments
from scripts.acceptance.skill_routing.diagnosis import verify_diagnosis_controls
from scripts.acceptance.skill_routing.discovery import TeamDiscoveryFrontdoorMissing
from scripts.acceptance.skill_routing.discovery import require_composite_discovery
from scripts.acceptance.skill_routing.environment import _candidate_environment
from scripts.acceptance.skill_routing.environment import capture_candidate_metadata
from scripts.acceptance.skill_routing.finalization import _finalize_routing_attempt
from scripts.acceptance.skill_routing.harness import command
from scripts.acceptance.skill_routing.harness import routing_hook_arguments
from scripts.acceptance.skill_routing.harness import routing_prompt
from scripts.acceptance.skill_routing.installations import _candidate_shadow_reason
from scripts.acceptance.skill_routing.installations import candidate_digests
from scripts.acceptance.skill_routing.installations import prepare_workspace
from scripts.acceptance.skill_routing.rehearsal import _prepare_upgrade_fixture
from scripts.acceptance.skill_routing.rehearsal import verify_upgrade_controls
from scripts.acceptance.skill_routing.source import REPO
from scripts.acceptance.skill_routing.supervisor import AttemptSupervisor
from scripts.acceptance.skill_routing import source as routing_source


def run_case(*, output, harness, model, case, repetition, mode="live", budget=180,
             routing_context=False, delegate_bin=None, prepared_context=False,
             plugin_first_fetch=False, plugin_startup_profile=None, plugin_startup_state="either"):
    run = output / f"{case['name']}-{repetition}"
    run.mkdir(mode=0o700)
    ownership = DirectoryOwner()
    try:
        workspace = run / "workspace"
        workspace = ownership.create("disposable workspace", workspace, run).directory
        if "team_scenario" in case and mode != "routing":
            raise ValueError("Team discovery cases require the isolated routing backend")
        upgrade = "upgrade_scenario" in case
        if upgrade and (harness != "codex" or mode != "routing"):
            raise ValueError("upgrade selection/behavior requires verified Codex routing isolation")
        if upgrade:
            prepare_workspace(workspace, harness, include_upgrade=True)
        else:
            prepare_workspace(workspace, harness)
        diagnosis = "paired_case_id" in case
        if prepared_context and (not routing_context or harness not in ("codex", "claude") or diagnosis or upgrade):
            raise ValueError("prepared context requires ordinary Claude/Codex routing context")
        if plugin_first_fetch and (harness != "claude" or not prepared_context or
                                   plugin_startup_profile is None):
            raise ValueError("first-fetch acceptance requires prepared Claude and an explicit test profile")
        if plugin_first_fetch and plugin_startup_state not in {"loaded", "not-loaded", "either"}:
            raise ValueError("invalid expected first-fetch startup state")
        if diagnosis and (harness != "codex" or mode != "routing" or not routing_context):
            raise ValueError("paired diagnosis requires Codex routing with candidate context")
        # Keep supervisor state beside the captured evidence. This makes the
        # acceptance run self-contained and works when the user's home is read-only.
        state_path = Path(tempfile.mkdtemp(prefix="state-", dir=output))
        state = ownership.adopt_created("Delegate state", state_path, output).directory
        env = dict(os.environ)
        if plugin_first_fetch:
            if plugin_startup_profile is None:
                raise ValueError("first-fetch acceptance requires an explicit native test profile")
            profile = Path(plugin_startup_profile)
            if not profile.is_absolute() or not profile.is_dir() or profile.is_symlink():
                raise ValueError("first-fetch test profile must be an existing absolute directory")
            if profile.resolve() == (Path.home() / ".claude").resolve():
                raise ValueError("first-fetch acceptance requires a dedicated native test profile")
            env["CLAUDE_CONFIG_DIR"] = str(profile.resolve())
        env.pop("DELEGATE_PUEUE_CONFIG", None)
        scratch = ownership.create("native lead scratch", run / "native-scratch", run).directory
        env["TMPDIR"] = str(scratch)
        native_shell = None
        if prepared_context and harness == "codex":
            native_shell = ownership.create("prepared Codex shell startup", run / "native-shell", run).directory
            env["ZDOTDIR"] = str(native_shell)
        prompt = routing_prompt(case, state)
        (run / "prompt.txt").write_text(prompt, encoding="utf-8")
        argv, stdin = command(harness, model, prompt, diagnosis=diagnosis or upgrade)
        if diagnosis:
            argv += diagnosis_arguments(workspace, run / "fixture")
        elif upgrade:
            argv += upgrade_fixture.arguments(workspace, run / "fixture")
        hook_arguments = []
        if routing_context and not diagnosis and not upgrade and not (prepared_context and harness == "claude"):
            hook_arguments = routing_hook_arguments(harness, workspace)
            argv += hook_arguments
        receipt = {"case": case, "repetition": repetition, "harness": harness,
                   "model_requested": model, "argv": argv, "status": "unreviewed", "mode": mode,
                   "budget_seconds": budget, "state_root": str(state), "candidate": candidate_digests(),
                   "routing_context": routing_context,
                   "prepared_context": prepared_context,
                   "plugin_first_fetch": plugin_first_fetch,
                   "plugin_startup_profile": str(plugin_startup_profile) if plugin_startup_profile is not None else None,
                   "plugin_startup_state": plugin_startup_state,
                   "hook_trust": "disabled" if diagnosis else (
                       "vetted-per-invocation" if routing_context and harness == "codex" else "native"),
                   "fixture_scenario": case.get("fixture_scenario") if mode == "routing" else None,
                   "team_scenario": case.get("team_scenario")}
        if delegate_bin is not None:
            delegate_bin = Path(delegate_bin).resolve()
            receipt["delegate_executable"] = str(delegate_bin)
    except BaseException:
        ownership.rollback()
        raise
    owner = None
    fetch_fixture = None
    first_fetch_observer = None
    try:
        shadow_reason = _candidate_shadow_reason(harness)
        if shadow_reason is not None and not prepared_context:
            receipt.update(status="blocked", reason=shadow_reason)
            return receipt
        delegate_bin = _candidate_environment(run, ownership, env, delegate_bin,
            state_root=state, explicit_root=case.get("root_mode") == "explicit")
        receipt.update(delegate_executable=str(delegate_bin))
        executable = shutil.which(harness)
        if not executable:
            raise FileNotFoundError("initiating harness missing")
        argv[0] = executable
        owner = AttemptSupervisor(run, env, ownership, state_root=state)
        # This ambient hint does not bind private provider admission. The
        # guard covers only Delegate labels observed in this attempt's queue.
        owner.processes.environment["DELEGATE_PUEUE_CONFIG"] = str(owner.config)
        owner.start()
        git = shutil.which("git")
        if not git:
            raise FileNotFoundError("git is required for disposable provider workspaces")
        owner.capture("git-init", [git, "init", "--quiet", str(workspace)])
        if upgrade:
            _prepare_upgrade_fixture(run, case, state_root=state)
        elif mode == "routing":
            _prepare_routing_fixture(run, owner, case, delegate_bin, state_root=state, ownership=ownership)
        receipt.update(capture_candidate_metadata(owner, delegate_bin))
        if upgrade:
            receipt["upgrade_controls"] = verify_upgrade_controls(
                owner, executable, workspace, ownership=ownership, model=model)
            receipt["upgrade_candidate"] = {name: candidate_digests(REPO / "skills" / name)
                                            for name in upgrade_fixture.SKILLS}
        elif diagnosis:
            receipt["diagnosis_controls"] = verify_diagnosis_controls(
                owner, executable, workspace, ownership=ownership, model=model)
        if prepared_context:
            fetch_arguments = {}
            first_fetch_controls = {}
            if plugin_first_fetch:
                first_fetch_controls = fetch_inventory.prepare_first_fetch(owner, executable)
                directory = ownership.create("native plugin fetch fixture", run / "plugin-fetch", run).directory
                fetch_fixture = plugin_startup.start(
                    owner, directory, REPO / "plugins/delegation-layer",
                    lease_seconds=min(900, budget + 30),
                )
                fetch_arguments["plugin_url"] = fetch_fixture.url
                first_fetch_controls["first_fetch_origin"] = fetch_fixture.origin
            prepared = candidate_context.prepare(owner, executable, harness, workspace, REPO, delegate_bin,
                                                   model=model, routing_arguments=tuple(hook_arguments), **fetch_arguments)
            argv += list(prepared.arguments)
            prepared_controls = {**prepared.evidence, **first_fetch_controls}
            receipt["prepared_controls"] = prepared_controls
            if native_shell is not None:
                prepared_controls["shell_startup_directory"] = str(native_shell)
        if plugin_first_fetch:
            first_fetch_observer = fetch_observation.FirstFetchObserver(
                run / "stdout.txt", scratch, routing_source.SKILL / "SKILL.md", prepared_controls)
            receipt["supervisor_result"] = owner.execute(argv, stdin, budget, on_progress=first_fetch_observer.sample)
        else:
            receipt["supervisor_result"] = owner.execute(argv, stdin, budget)
        require_composite_discovery(run, case)
        if prepared_context:
            candidate_context.require_source(prepared.skill, REPO)
            require_read = case.get("external") is True or case.get("require_candidate_read") is True
            if fetch_fixture is not None:
                fetch = fetch_fixture.observation(timeout=5)
                (run / "plugin-fetch.jsonl").write_bytes(
                    plugin_startup.read_fetch_record(fetch_fixture.directory / "requests.jsonl"))
                receipt["plugin_fetch"] = {"url": fetch_fixture.url, "archive": fetch_fixture.archive,
                                            "observation": fetch}
                receipt["prepared_observation"] = fetch_receipt.verify_first_fetch(
                    prepared_controls, run / "stdout.txt", source_skill=routing_source.SKILL / "SKILL.md",
                    fetch=fetch, inventory=run / "prepared-plugin-inventory/stdout.txt",
                    require_read=require_read, expected_state=plugin_startup_state,
                    snapshot=run / "plugin-first-fetch.json", observer=first_fetch_observer)
                if receipt["prepared_observation"]["startup_state"] == "not-loaded":
                    receipt.update(status="blocked", reason="plugin_startup_not_loaded",
                                   guidance="The archive was served but the plugin is not ready; the cause is unverified. "
                                   "After this run closes, "
                                   "select a later native start explicitly; do not redispatch automatically.")
            else:
                receipt["prepared_observation"] = run_evidence.verify_run(
                    harness, prepared.evidence, run / "stdout.txt", source_skill=routing_source.SKILL / "SKILL.md",
                    require_read=require_read)
    except FileNotFoundError:
        receipt.update(status="blocked", reason="required_executable_missing")
    except TimeoutError:
        receipt.update(status="failed", reason="supervised_deadline_exceeded")
    except candidate_context.PreparedSkillConfigurationChanged:
        receipt.update(status="blocked", reason="prepared_skill_config_replaced",
                       guidance="Prepare a dedicated native context that preserves unrelated visible skills.")
    except fetch_inventory.FirstFetchProfileUnverified:
        receipt.update(status="blocked", reason="plugin_first_fetch_profile_unverified",
                       guidance="Select an operator-prepared dedicated test profile with no externally installed, "
                       "synced, session or skills-directory plugins; native built-ins are allowed and recorded. "
                       "The runner does not change profile settings, installed plugins, or credentials.")
    except fetch_observation.FirstFetchObservationUnverified as error:
        guidance = {
            "window_unobserved": "The stable native file window was not observed before exit; origin remains unverified.",
            "native_evidence_invalid": "Native first-fetch file or transcript evidence was unsafe, ambiguous, changed or oversized.",
            "source_changed": "The reviewed first-fetch source was unavailable, changed or exceeded its existing fixture bound.",
            "launch_scratch_unverified": "The owned first-fetch launch scratch was not verified fresh and empty; no files were removed.",
        }
        receipt.update(status="blocked", reason="plugin_first_fetch_" + error.reason, guidance=guidance[error.reason])
    except TeamDiscoveryFrontdoorMissing:
        receipt.update(status="blocked", reason="team_discovery_frontdoor_missing",
                       guidance="Both Teams default show and list must use the fixture-controlled Delegate command.")
    except (OSError, ValueError, RuntimeError) as error:
        # Detailed diagnostics stay in the private process evidence.
        receipt.update(status="blocked", reason="prerequisite_or_supervisor_failed",
                       error_type=type(error).__name__)
    finally:
        if fetch_fixture is not None:
            try:
                fetch_fixture.close()
            except (OSError, RuntimeError, ValueError, TimeoutError):
                receipt.update(status="failed", reason="plugin_fetch_cleanup_unproven")
        _finalize_routing_attempt(run, owner, ownership, receipt)
    print(f"{run.name}: {receipt['status']}", flush=True)
    return receipt
