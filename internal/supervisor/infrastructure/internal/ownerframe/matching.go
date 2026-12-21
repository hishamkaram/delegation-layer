package ownerframe

// Compare every echoed selection independently from the observed disposition.
func (r OwnerReply) MatchesRequestedSubject(request OwnerRequest) bool {
	return r.RootID == request.RootID && r.OwnerRef == request.Owner && r.PublicationSHA256 == request.PublicationSHA256 && r.Action == request.Action && r.Context == request.Context && r.Source == request.Source && r.RestartFrom == request.RestartFrom && r.Initial == request.Initial && (request.Action == OwnerEnsureOther || r.InitialResultFor == request.InitialResultFor)
}
