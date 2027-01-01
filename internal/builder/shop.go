package builder

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/boracomet/gockpit/internal/core"
)

// The small shop is a form with things in it. What an order costs is counted on the server from the prices that were put
// online, never from what the browser says.

const mostOfOne = 999

// money is a price somebody wrote: "90 ₺", "€ 3,50" or "1.234,50 TL".
type money struct {
	cents         int64
	before, after string // what stands around the number
	point         string // between the whole and its hundredths, "" when the price has none
}

var (
	reMoney = regexp.MustCompile(`^([^0-9]*)([0-9][0-9., \x{a0}]*?)([^0-9., \x{a0}][^0-9]*|[ \x{a0}][^0-9]*)?$`)
	reCents = regexp.MustCompile(`^(.*[0-9])([.,])([0-9]{1,2})$`)
	reWhole = regexp.MustCompile(`^[0-9]{1,9}$|^[0-9]{1,3}(?:[., \x{a0}][0-9]{3}){1,2}$`)
)

func readMoney(s string) (m money, ok bool) {
	f := reMoney.FindStringSubmatch(strings.TrimSpace(s))
	if f == nil {
		return m, false
	}
	m.before, m.after = f[1], f[3]
	whole, part := f[2], "00"
	if c := reCents.FindStringSubmatch(whole); c != nil {
		whole, m.point, part = c[1], c[2], (c[3] + "0")[:2]
	}
	if !reWhole.MatchString(whole) {
		return m, false
	}
	n, err := strconv.ParseInt(strings.NewReplacer(".", "", ",", "", " ", "", "\u00a0", "").Replace(whole)+part, 10, 64)
	m.cents = n
	return m, err == nil
}

// like tells whether both are in the same currency, written in the same way.
func (m money) like(o money) bool {
	return strings.TrimSpace(m.before) == strings.TrimSpace(o.before) && strings.TrimSpace(m.after) == strings.TrimSpace(o.after)
}

// goods are the things of a shop that can be ordered, with their places.
func goods(t Part) bool { return len(t.Items) > 0 }

// How many of a thing are left is what somebody counted less what was ordered since. The program behind the form keeps the
// second number in this file, beside the messages. A new count has a new name and begins without orders.
const StockFile = "stock.json"

var (
	reStock = regexp.MustCompile(`^[0-9]{1,5}$`)
	reLot   = regexp.MustCompile(`^[0-9a-f]{16}$`)
)

func (i *Item) fixStock(n int) error {
	if i.Stock = strings.TrimSpace(i.Stock); i.Stock == "" {
		i.Lot = ""
		return nil
	}
	if !reStock.MatchString(i.Stock) {
		return core.Bad("items", core.Tf("How many there are is a whole number up to 99999, or empty. Look at number %d.", "Stok 99999'a kadar bir tam sayıdır ya da boş kalır. %d numaralı olana bakın.", n))
	}
	k, _ := strconv.Atoi(i.Stock)
	i.Stock = strconv.Itoa(k)
	if !reLot.MatchString(i.Lot) {
		var raw [8]byte
		_, _ = rand.Read(raw[:])
		i.Lot = hex.EncodeToString(raw[:])
	}
	return nil
}

// count is the name of a count: another number is another count.
func (i Item) count() string {
	if i.Stock == "" {
		return ""
	}
	return i.Lot + ":" + i.Stock
}

// Sold reads that file. It belongs to the customer, so there may be anything in it.
func Sold(text string) map[string]int {
	var m map[string]int
	if json.Unmarshal([]byte(text), &m) != nil {
		return nil
	}
	return m
}

// Left is how many of a thing there still are, "" when nobody counts.
func (i Item) Left(sold map[string]int) string {
	n, err := strconv.Atoi(i.Stock)
	if err != nil {
		return ""
	}
	return strconv.Itoa(min(max(n-sold[i.count()], 0), n))
}

// Recount takes over what the window of a shop says: the number that stood there and came back means that nobody counted
// again, so the old count goes on.
func (i *Item) Recount(had string, old []Item) {
	for _, x := range old {
		if i.Lot != "" && x.Lot == i.Lot && strings.TrimSpace(i.Stock) == had {
			i.Stock = x.Stock
			return
		}
	}
	i.Lot = ""
}

// HasStock tells whether anything in this website is counted.
func (s *Site) HasStock() bool { return slices.ContainsFunc(s.Pages, s.counted) }

// counted tells whether anything on this page can run out. What has is hidden by a style sheet of the program behind the form.
func (s *Site) counted(p Page) bool {
	for _, t := range p.Parts {
		for _, x := range t.Items {
			if x.Stock != "" {
				return true
			}
		}
	}
	return false
}

func (t *Part) fixShop() error {
	var first money
	for i := range t.Items {
		if err := t.Items[i].fixStock(i + 1); err != nil {
			return err
		}
		x := t.Items[i]
		m, ok := readMoney(x.Price)
		if x.Title == "" || !ok {
			return core.Bad("items", core.Tf("In a shop everything has a name and a price such as 3.50 €. Look at number %d.", "Mağazada her şeyin bir adı ve 90 ₺ gibi bir fiyatı olur. %d numaralı olana bakın.", i+1))
		}
		if i == 0 {
			first = m
		} else if !m.like(first) {
			return core.Bad("items", core.Tf("All prices of a shop need the same currency. Look at number %d.", "Bir mağazadaki bütün fiyatlar aynı para biriminde olmalı. %d numaralı olana bakın.", i+1))
		}
	}
	for _, x := range []struct {
		field string
		at    *string
	}{{"carry", &t.Carry}, {"free", &t.Free}} {
		if err := words(x.field, x.at, 40); err != nil {
			return err
		}
		if *x.at == "" {
			continue
		}
		m, ok := readMoney(*x.at)
		if !ok || len(t.Items) > 0 && !m.like(first) {
			return core.Bad(x.field, core.T("Write a sum in the same currency as the prices, or leave it empty.", "Fiyatlarla aynı para biriminde bir tutar yazın ya da boş bırakın."))
		}
		if m.cents == 0 {
			*x.at = ""
		}
	}
	if t.Carry == "" && t.Free != "" {
		return core.Bad("carry", core.T("Say what delivery costs below that sum.", "Bu tutarın altında kargonun kaç para olduğunu yazın."))
	}
	return nil
}

// shop is what the program behind the form knows about the things.
func (t *Part) shop(words map[string]string) string {
	var b strings.Builder
	before, after, point := "", "", ""
	for _, x := range t.Items {
		m, _ := readMoney(x.Price)
		before, after = m.before, m.after
		if point == "" {
			point = m.point
		}
		stock := "null"
		if x.Stock != "" {
			stock = x.Stock
		}
		fmt.Fprintf(&b, "array(%s, %d, %s, %s), ", php(x.Title), m.cents, stock, php(x.count()))
	}
	carry, _ := readMoney(t.Carry)
	free, _ := readMoney(t.Free)
	if point == "" {
		point = carry.point
	}
	return fmt.Sprintf("array('before' => %s, 'after' => %s, 'point' => %s, 'most' => %d, 'total' => %s, 'phone' => %s, 'address' => %s, 'carry' => %d, 'free' => %d, 'delivery' => %s, 'goods' => array(%s))",
		php(before), php(after), php(point), mostOfOne, php(words["total"]), php(words["phone"]), php(words["address"]), carry.cents, free.cents, php(words["delivery"]), strings.TrimSuffix(b.String(), ", "))
}
