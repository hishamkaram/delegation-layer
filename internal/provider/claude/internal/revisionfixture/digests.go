package revisionfixture

// The advisory revisions, now frozen for replay, and the current follow-up
// revisions use version strings no earlier digest of the same mode uses; their
// digests are pinned so a contract edit that silently stops matching its
// frozen clause fails here.
const (
	AuthenticationReadInteractiveDigest  = "01cf5f4ac1c18ed58d505d6e28c190c2b67710a3e03253bb131f2467fc571a41"
	AuthenticationWriteInteractiveDigest = "c1bdfb35404669479813bfc43e42788e7d1c0e66b11a3502aab4aa02b6f01e5c"
	GuidanceReadInteractiveDigest        = "2de29f5e8ec962127a8b8a8e9d47437ac8a4ac42ad3d252b9e3d5f3e4afb460b"
	GuidanceWriteInteractiveDigest       = "2b4d98ec4b86d6a7f69ce20855fee82f0899275e088d384c80d55aa3ccd70cff"
	FollowUpReadDigest                   = "ad2a736b3818a894ff05cf199232b5f3ca68b12a3adedf46162a34ee13b4529e"
	FollowUpWriteDigest                  = "59e9269aec10199c1d2f1aa1dbc96e3722323a9a5280441afd71befd9835585c"
	FollowUpReadInteractiveDigest        = "5ced78e26beaa8dce20007741b0d802093fb290f86cef312a247b5797806ae9a"
	FollowUpWriteInteractiveDigest       = "dafdd1952e3b31110f3a63c4478819a26020b3c0692722e0bfde79d78898778d"
	AdvisoryReadDigest                   = "a4f38219dcb1a105cf20c75f54341effde2310b6a15f61665a3b597eaa205fa8"
	AdvisoryWriteDigest                  = "7b64659e74a5b11e4717b5f942efa577544c2dd0730479e0f47a05ff0402bd8b"
	AdvisoryReadInteractiveDigest        = "f06decd5719453bb8282dcb464befef53e0511e63b05ca71cf78b32bc622876c"
	AdvisoryWriteInteractiveDigest       = "2e7aeed42a66ad48127010a0591187a83a39c58a02973b1037542052020b2b95"
	ScopedReadInteractiveDigest          = "9a104f6c0941b9604ce04a5fe209699de17a3e1ac659e30a58b99ec32939b7d0"
	ScopedWriteInteractiveDigest         = "bd63d2e508a83af6e92ccd98dee85eded7ab2ca484d44d388af3b66bc405a2d5"
)
