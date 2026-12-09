package client

import (
	"context"
	"net/http"
	"net/url"

	"github.com/dualface/kander/v2/api"
)

func (p *Project) preparePublicationRoster(ctx context.Context, request api.PublicationPrepare) (api.Publication, error) {
	var value api.Publication
	if p.c.requestProtocol() < 8 {
		return value, &api.Error{Code: api.CodeProtocolIncompatible, Message: "large review publications require server protocol 8"}
	}
	digest, err := api.PublicationRosterDigest(request)
	if err != nil {
		return value, err
	}
	members := request.Members
	request.Members = nil
	binding := api.PublicationRosterBinding{Digest: digest, Count: uint64((len(members)-1)/api.RosterPartLimit + 1)}
	request.Roster = &binding
	final := call{method: http.MethodPost, path: p.path("publications"), body: request, key: NewKey()}
	if err = p.c.do(ctx, final, &value); !api.IsCode(err, api.CodeRosterIncomplete) {
		return value, err
	}
	for index := range binding.Count {
		n := min(len(members), api.RosterPartLimit)
		part := api.PublicationRosterPart{PublicationRosterBinding: binding, Index: index, Members: members[:n]}
		if err := p.c.do(ctx, call{method: http.MethodPost, path: p.path("publications", url.PathEscape(request.ID), "roster-parts"), body: part}, nil); err != nil {
			return value, err
		}
		members = members[n:]
	}
	err = p.c.do(ctx, final, &value)
	return value, err
}
