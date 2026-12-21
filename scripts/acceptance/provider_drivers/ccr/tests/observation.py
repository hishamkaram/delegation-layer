"""Refusal evidence shared by the CCR publication and snapshot scenarios."""




ROOT_ID = "f" * 32


def cpu_refusal_observation():
    task_id = "c" * 32
    return {"task_id": task_id, "natural_wait": True, "exit_code": 1, "response": {
        "schema_version": 1, "command": "dispatch", "root_id": ROOT_ID, "task_id": task_id,
        "task_record": "unknown", "admission": "unknown", "liveness": "undetermined", "publication": "unknown",
        "failure": {"code": "resource_pressure", "stage": "check-resources",
                    "reason_code": "host_cpu_sustained", "next_action": "stop_and_report"},
        "resource_admission": {"status": "pressure"},
    }}
