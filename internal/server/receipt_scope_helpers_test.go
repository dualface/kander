package server

func scopedReceiptPath(operation, key, token string) string {
	return receiptScope{key: key, holder: holderDigest(holder{token: token})}.receipt(operation).key()
}

func legacyReceiptPath(key string) string { return legacyReceipt(key).key() }
