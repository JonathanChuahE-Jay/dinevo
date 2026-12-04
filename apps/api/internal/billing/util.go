package billing

import "encoding/json"

func jsonLines(l []invoiceLine) []byte {
	b, _ := json.Marshal(l)
	return b
}
