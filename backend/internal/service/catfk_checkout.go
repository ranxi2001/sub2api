package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"time"

	"golang.org/x/net/html"
	"golang.org/x/net/publicsuffix"
)

var catfkCheckoutAmount = regexp.MustCompile(`^[0-9]{1,16}(\.[0-9]{1,8})?$`)

// The cashier is optional enrichment for an already saved order. Preserve its
// original payment link on timeout, unexpected markup, or unsupported channels.
func (s *CatfkService) alipayCheckoutQR(ctx context.Context, payment *CatfkPayment) string {
	checkout, err := url.Parse(payment.PayURL)
	if err != nil || !catfkHTTPS(checkout, "catfk.com") || checkout.Path != "/payApi/AlipayPc/pay.html" ||
		checkout.RawQuery != "trade_no="+payment.TradeNo {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	jar, _ := cookiejar.New(&cookiejar.Options{PublicSuffixList: publicsuffix.List})
	client := &http.Client{Transport: s.client.Transport, Jar: jar, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		// Only follow the cashier's GET navigation. Never replay the signed POST.
		if len(via) > 4 || r.Method != http.MethodGet || via[0].Method != http.MethodPost ||
			(!catfkHTTPS(r.URL, "unitradeprod.alipay.com") && !catfkHTTPS(r.URL, "excashier.alipay.com")) {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	get, err := http.NewRequestWithContext(ctx, http.MethodGet, checkout.String(), nil)
	if err != nil {
		return ""
	}
	page := catfkCheckoutPage(client, get)
	if page == nil {
		return ""
	}
	action, fields := catfkAlipayForm(page, payment)
	if action == nil {
		return ""
	}
	post, err := http.NewRequestWithContext(ctx, http.MethodPost, action.String(), strings.NewReader(fields.Encode()))
	if err != nil {
		return ""
	}
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	post.Header.Set("Referer", "https://catfk.com/")
	cashier := catfkCheckoutPage(client, post)
	if cashier == nil {
		return ""
	}
	for input := range cashier.Descendants() {
		if input.Data == "input" && catfkAttr(input, "id") == "J_qrCode" && catfkAttr(input, "name") == "qrCode" {
			qr, err := url.Parse(catfkAttr(input, "value"))
			if err == nil && catfkHTTPS(qr, "qr.alipay.com") && qr.Path != "" && qr.Path != "/" && len(qr.String()) <= 2048 {
				return qr.String()
			}
		}
	}
	return ""
}

func catfkAlipayForm(page *html.Node, payment *CatfkPayment) (*url.URL, url.Values) {
	for form := range page.Descendants() {
		if form.Data != "form" || catfkAttr(form, "id") != "alipaysubmit" || !strings.EqualFold(catfkAttr(form, "method"), "post") {
			continue
		}
		action, err := url.Parse(catfkAttr(form, "action"))
		if err != nil || !catfkHTTPS(action, "openapi.alipay.com") || action.Path != "/gateway.do" ||
			(action.RawQuery != "" && !strings.EqualFold(action.RawQuery, "charset=utf-8")) {
			return nil, nil
		}
		fields := url.Values{}
		for input := range form.Descendants() {
			if input.Data == "input" && strings.EqualFold(catfkAttr(input, "type"), "hidden") {
				name := catfkAttr(input, "name")
				if name == "" || fields.Has(name) || action.Query().Has(name) && name != "charset" {
					return nil, nil
				}
				fields.Set(name, catfkAttr(input, "value"))
			}
		}
		var order struct {
			Trade string      `json:"out_trade_no"`
			Total json.Number `json:"total_amount"`
		}
		if fields.Get("method") != "alipay.trade.page.pay" || fields.Get("sign") == "" ||
			json.Unmarshal([]byte(fields.Get("biz_content")), &order) != nil || order.Trade != payment.TradeNo {
			return nil, nil
		}
		if !catfkCheckoutAmount.MatchString(order.Total.String()) {
			return nil, nil
		}
		if payment.Total != "" && (!catfkCheckoutAmount.MatchString(payment.Total.String()) || normalizeCatfkAmount(payment.Total.String()) != normalizeCatfkAmount(order.Total.String())) {
			return nil, nil
		}
		payment.Total = order.Total
		return action, fields
	}
	return nil, nil
}

func normalizeCatfkAmount(amount string) string {
	whole, fraction, _ := strings.Cut(amount, ".")
	return strings.TrimLeft(whole, "0") + "." + strings.TrimRight(fraction, "0")
}

func catfkHTTPS(u *url.URL, host string) bool {
	return u.Scheme == "https" && u.Host == host && u.User == nil && u.Fragment == "" && u.RawPath == ""
}

func catfkAttr(n *html.Node, key string) string {
	for _, attr := range n.Attr {
		if attr.Key == key {
			return attr.Val
		}
	}
	return ""
}

func catfkCheckoutPage(client *http.Client, req *http.Request) *html.Node {
	// Request the PC cashier, matching the channel named in the order link.
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/144.0.0.0 Safari/537.36")
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	const limit = 512 << 10
	r := &io.LimitedReader{R: resp.Body, N: limit + 1}
	page, err := html.Parse(r)
	if err != nil || r.N == 0 {
		return nil
	}
	return page
}
