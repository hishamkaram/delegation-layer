"""Both task and inspection registrations must omit new custody placements."""

from scripts.acceptance.directories.policy import require


CUSTODY_NAMESPACE_KINDS = ("tasks", "inspections")


def require_unplaced_registrations(closures):
    """Report fresh registered namespaces only when every registration omits custody placement."""
    require(isinstance(closures, dict), "managed lifetime closure is invalid")
    evidence = {}
    for kind in CUSTODY_NAMESPACE_KINDS:
        namespaces = closures.get(kind)
        require(isinstance(namespaces, dict), "managed lifetime closure omitted " + kind)
        registered = []
        for identity, closure in sorted(namespaces.items()):
            label = "%s %s" % (kind[:-1], identity)
            require(isinstance(closure, dict), label + " lifetime closure is invalid")
            registration = closure.get("registration")
            if registration is not None:
                require(isinstance(registration, dict), label + " lifetime registration is invalid")
                require("custody_placement" not in registration,
                        label + " lifetime registration contains custody placement")
                registered.append(identity)
        require(registered, "no %s lifetime registration was recorded" % kind)
        evidence[kind] = registered
    return evidence
