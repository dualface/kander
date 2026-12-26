package server_test

import (
	"maps"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestLocalStartOrderHostRestriction(t *testing.T) {
	t.Parallel()
	for _, target := range []struct {
		host, client, code string
	}{{"bound", "bound-client", ""}, {"other", "other-client", api.CodeRemoteRequired}, {"unknown", "", api.CodeHostUnknown}} {
		t.Run(target.host, func(t *testing.T) {
			f := newFixture(t)
			c, err := client.New(f.http.URL, "requester")
			testassert.NoErr(t, err)

			info, err := c.RegisterBinding(t.Context(), api.RegisterProject{Name: "demo", Local: api.LocalRemote("bound-client", strings.Repeat("a", 64))})
			testassert.NoErr(t, err)

			p := c.Project(info.ID)
			task := todoTask(t, p, "local-host")
			if target.client != "" {
				f.host(target.client, target.host).beat()
			}
			before := localOrderRecords(t, info.BoardPath)
			_, err = p.CreateStartOrder(t.Context(), "", api.NewStartOrder{TaskID: task.TaskID, Host: target.host})
			if target.code != "" {
				expectCode(t, err, target.code)
				if after := localOrderRecords(t, info.BoardPath); !maps.Equal(before, after) {
					t.Fatal("refusal wrote service records")
				}
			} else {
				testassert.NoErr(t, err)
			}
		})
	}
}

func localOrderRecords(t *testing.T, boardPath string) map[string]string {
	t.Helper()
	records := map[string]string{}
	testassert.NoErr(t, board.WithReadOnlySnapshot(boardPath, func(r *board.ReadTx) error {
		orders, err := r.ListStartOrders("", "")
		if err != nil {
			return err
		}
		for _, o := range orders {
			records["start-orders/"+o.OrderID] = string(o.Payload)
		}
		docs, err := r.ListGroupDocuments("00000000-service-group", "")
		if err != nil {
			return err
		}
		for _, doc := range docs {
			data, ok, err := r.ReadGroupDocument("00000000-service-group", doc)
			if err != nil {
				return err
			}
			if ok {
				records["group/"+doc] = string(data)
			}
		}
		return nil
	}))

	return records
}
