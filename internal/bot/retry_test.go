package bot

import "testing"

// retryableDelivery must only retry transient failures. A shop owner who has
// never linked to the bot will keep rejecting the send forever — retrying
// that just wastes outbox rows and never completes.
func TestRetryableDeliveryRejectsNeverLinkedOwner(t *testing.T) {
	cases := []struct {
		name string
		d    deliveryResult
		want bool
	}{
		{"成功无需重试", deliveryResult{OwnerOK: true}, false},
		{"店主从未私聊过机器人，不可重试", deliveryResult{OwnerOK: false, OwnerNeverLinked: true}, false},
		{"网络/超时失败，可重试", deliveryResult{OwnerOK: false, OwnerNeverLinked: false}, true},
	}
	for _, c := range cases {
		if got := retryableDelivery(c.d); got != c.want {
			t.Errorf("%s: retryableDelivery() = %v，期望 %v", c.name, got, c.want)
		}
	}
}
