package ocr

import (
	"testing"

	"github.com/shopspring/decimal"
)

func TestParseTextGcashReceipt(t *testing.T) {
	text := `GCash
You have successfully sent
PHP 2,000.00 to Juan Dela Cruz
Ref No. 1234 5678 9012
Date: Nov 12, 2026 10:30 AM`

	got := ParseText(text)
	if got.Amount == nil || !got.Amount.Equal(decimal.RequireFromString("2000.00")) {
		t.Fatalf("amount = %v, want 2000.00", got.Amount)
	}
	if got.Reference != "123456789012" {
		t.Errorf("reference = %q, want 123456789012", got.Reference)
	}
}

func TestParseTextAmountLabel(t *testing.T) {
	text := `Payment successful
Amount: P 500.50
Reference Number: 0012345678901`
	got := ParseText(text)
	if got.Amount == nil || !got.Amount.Equal(decimal.RequireFromString("500.50")) {
		t.Fatalf("amount = %v, want 500.50", got.Amount)
	}
	if got.Reference != "0012345678901" {
		t.Errorf("reference = %q", got.Reference)
	}
}

func TestParseTextMissingFields(t *testing.T) {
	got := ParseText("Gcash receipt without useful fields")
	if got.Amount != nil {
		t.Errorf("amount = %v, want nil", got.Amount)
	}
	if got.Reference != "" {
		t.Errorf("reference = %q, want empty", got.Reference)
	}
}
