package revisionfixture

// The retained unscoped revisions are the claude:print admissions made before
// message scope existed: the read-only native-permissions-v4 and workspace-write
// native-permissions-v5 references, and the interactive-v4 references. Their
// bytes, unscoped attribution policy, and end-of-stream behavior stay frozen;
// the frozen scoped digests of the same versions are pinned beside them.
const (
	UnscopedReadDigest       = "f7c1053edce279071b9caa46f727cf196d5998fc05d07afdf9c5378acd9eb25c"
	ScopedReadDigest         = "b3c26a3eae4e39d6a68f55e191b7ac2aa7f05476103ee2d111de0fd873880f0d"
	UnscopedWriteDigest      = "333a689a864dfb03ecd4a6eace97bcf6964fea96768ddbbb86a92d98c4a7a76b"
	ScopedWriteDigest        = "27bf2e76be4185559ecaa8cfbd404d81744281298b6a29b6bf99ab4e1f4b1b29"
	UnscopedReadInteractive  = "4ae385f7773f6c9308186978b2727b584d18c367590d02e24997a6f699fb13ac"
	UnscopedWriteInteractive = "b5fe9380ce877f896a2ef0fa84a9a45365582aee182faa535a82e4574505f641"
)
