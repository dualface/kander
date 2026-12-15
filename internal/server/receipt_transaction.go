package server

import (
	"encoding/json"
	"net/http"

	"github.com/dualface/kander/v2/internal/board"
)

func (p *project) stageOperationReceiptTx(tx *board.Tx, scope receiptScope, operation string, request, body any) error {
	return p.stageOperationReceiptStatusTx(tx, scope, operation, request, http.StatusOK, body)
}

func (p *project) stageOperationReceiptStatusTx(tx *board.Tx, scope receiptScope, operation string, request any, status int, body any) error {
	return p.stageReceiptAtTx(tx, scope.receipt(operation), scope, operation, request, status, body)
}

func (p *project) stageReceiptAtTx(tx *board.Tx, at receiptAt, scope receiptScope, operation string, request any, status int, body any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return p.writeReceiptTx(tx, at, receipt{
		Schema:    receiptSchema,
		Key:       scope.key,
		Operation: operation,
		Digest:    requestDigest(operation, request),
		Status:    receiptDone,
		HTTP:      status,
		Body:      data,
		CreatedAt: p.server.now(),
	})
}
