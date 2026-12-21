package ownerframe

func ReplyFor(request OwnerRequest, code OwnerReplyCode) OwnerReply {
	return OwnerReply{Protocol: request.Protocol, RootID: request.RootID, OwnerRef: request.Owner, PublicationSHA256: request.PublicationSHA256, Action: request.Action, Target: request.Target, Context: request.Context, Source: request.Source, RestartFrom: request.RestartFrom, Initial: request.Initial, InitialResultFor: request.InitialResultFor, Code: code}
}
