// Package ocr extracts Gcash receipt fields from a transfer screenshot via
// the external tesseract binary. OCR is best-effort: callers must still keep
// the leader's manual confirmation step.
package ocr

import (
	"context"
	"errors"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

var ErrUnavailable = errors.New("tesseract 未安装")

type Result struct {
	Text      string
	Amount    *decimal.Decimal
	Reference string
}

var (
	amountLabeled  = regexp.MustCompile(`(?i)(?:amount|total(?:\s*amount)?|sent|paid)\s*[:\-]?\s*(?:PHP|P|₱)?\s*([0-9][0-9,]*(?:\.[0-9]{1,2})?)`)
	amountCurrency = regexp.MustCompile(`(?i)(?:PHP|₱|P)\s*([0-9][0-9,]*(?:\.[0-9]{1,2})?)`)
	amountDecimal  = regexp.MustCompile(`([0-9][0-9,]*\.[0-9]{2})`)
	refLine        = regexp.MustCompile(`(?im)^.*ref(?:erence)?(?:\s*(?:no|number))?[^\n]*$`)
	alnumRun       = regexp.MustCompile(`[0-9A-Za-z]{6,}`)
)

// Recognize runs tesseract on an image file and parses the text.
func Recognize(path string) (*Result, error) {
	bin, err := exec.LookPath("tesseract")
	if err != nil {
		return nil, ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, path, "stdout", "-l", "eng", "--psm", "6").Output()
	if err != nil {
		return nil, err
	}
	res := ParseText(string(out))
	return &res, nil
}

// ParseText extracts the transfer amount and reference number from OCR text.
func ParseText(text string) Result {
	res := Result{Text: strings.TrimSpace(text)}
	normalized := strings.ReplaceAll(text, "₱", "PHP")

	for _, rx := range []*regexp.Regexp{amountLabeled, amountCurrency, amountDecimal} {
		m := rx.FindStringSubmatch(normalized)
		if len(m) < 2 {
			continue
		}
		if amount, ok := parseAmount(m[1]); ok {
			res.Amount = &amount
			break
		}
	}
	res.Reference = parseReference(text)
	return res
}

func parseAmount(raw string) (decimal.Decimal, bool) {
	raw = strings.ReplaceAll(strings.TrimSpace(raw), ",", "")
	amount, err := decimal.NewFromString(raw)
	if err != nil || !amount.IsPositive() || amount.GreaterThan(decimal.NewFromInt(100000000)) {
		return decimal.Zero, false
	}
	return amount, true
}

func parseReference(text string) string {
	for _, line := range refLine.FindAllString(text, -1) {
		digits := strings.Map(func(r rune) rune {
			if r >= '0' && r <= '9' {
				return r
			}
			return -1
		}, line)
		if len(digits) >= 6 {
			if len(digits) > 64 {
				digits = digits[:64]
			}
			return digits
		}
		best := ""
		for _, run := range alnumRun.FindAllString(line, -1) {
			if len(run) > len(best) && hasEnoughDigits(run) {
				best = run
			}
		}
		if best != "" {
			return best
		}
	}
	return ""
}

func hasEnoughDigits(s string) bool {
	n := 0
	for _, c := range s {
		if c >= '0' && c <= '9' {
			n++
		}
	}
	return n >= 4
}
