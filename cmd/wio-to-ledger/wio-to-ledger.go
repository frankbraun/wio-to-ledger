package main

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/frankbraun/ledger-go/ledger"
)

const (
	wioAccountBase = "Assets:Checkings:Wio"
	vatRate        = 5.0
)

func currencyToSubAccount(currency string) (string, error) {
	switch currency {
	case "AED":
		return ":Dirham", nil
	case "USD":
		return ":Dollar", nil
	}
	return "", fmt.Errorf("currency unknown: %s", currency)
}

func getAccount(
	txType string,
	desc string,
	accountMap map[string]string,
) (account string, calcVAT bool, err error) {
	switch txType {
	case "Fees":
		if desc == "Foreign exchange transaction fee" ||
			desc == "Swift International Transaction Fee" {
			return "Expenses:Banking:Fees", true, nil
		} else if strings.HasPrefix(desc, "Subscription fee for ") {
			return "Expenses:Banking:Subscription", true, nil
		}
		return "", false, fmt.Errorf("cannot determine account for txType '%s' and description: %s",
			txType, desc)
	}
	a, ok := accountMap[desc]
	if ok {
		return a, false, nil
	}
	return "", false, fmt.Errorf("cannot determine account for txType '%s' and description: %s",
		txType, desc)
}

func cleanDescription(desc string) string {
	desc = strings.ReplaceAll(desc, " MR ", " ")
	desc = strings.ReplaceAll(desc, " DR ", " ")
	desc = strings.TrimPrefix(desc, "From")
	desc = strings.TrimPrefix(desc, "To")
	return strings.TrimSpace(desc)
}

type WioEntry struct {
	Currency     string
	TxType       string
	Date         time.Time
	Desc         string
	Amount       float64
	FromCurrency string  // optional
	FromAmount   float64 // optional
}

func (e *WioEntry) String() string {
	return e.Date.Format(time.DateOnly) + "," + fmt.Sprintf("%.2f", e.Amount)
}

func (e *WioEntry) Print(i int) {
	fmt.Printf("%2d: %s,%s,%s\n",
		i+1,
		e.Desc,
		e.Date.Format(time.DateOnly),
		fmt.Sprintf("%.2f", e.Amount))
}

type WioEntries []WioEntry

func (entries WioEntries) Print() {
	for i, e := range entries {
		e.Print(i)
	}
}

func (e WioEntries) Len() int           { return len(e) }
func (e WioEntries) Swap(i, j int)      { e[i], e[j] = e[j], e[i] }
func (e WioEntries) Less(i, j int) bool { return e[i].Date.Before(e[j].Date) }

func getWioEntries(filename string, verbose bool) (WioEntries, error) {
	fp, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	defer fp.Close()

	r := csv.NewReader(fp)
	// skip first line with legend
	if _, err := r.Read(); err != nil {
		return nil, err
	}

	var wioEntries WioEntries

	for {
		record, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}

		currency := record[5]
		txType := record[6]
		date := record[7]
		desc := cleanDescription(record[9])
		amount := record[10]

		t, err := time.Parse(time.DateOnly, date)
		if err != nil {
			return nil, err
		}
		sum, err := strconv.ParseFloat(amount, 64)
		if err != nil {
			return nil, err
		}

		wioEntries = append(wioEntries, WioEntry{
			Currency: currency,
			TxType:   txType,
			Date:     t,
			Desc:     desc,
			Amount:   sum,
		})
	}

	sort.Stable(wioEntries)

	if verbose {
		for _, e := range wioEntries {
			fmt.Fprintf(os.Stderr, "wio entry: %+v\n", e)
		}
	}

	return wioEntries, nil
}

func processCurrencyExchanges(inEntries WioEntries) (WioEntries, error) {
	var outEntries WioEntries
	skipmap := make(map[int]bool)

	inEntries.Print()

outer:
	for i, e := range inEntries {
		//fmt.Printf("i=%d\n", i+1)
		if skipmap[i] {
			continue
		}
		if e.TxType == "Currency exchange" {
			// find matching line
			for j := i + 1; j < len(inEntries); j++ {
				//fmt.Printf("j=%d\n", j+1)
				if inEntries[j].TxType == "Currency exchange" &&
					inEntries[j].Date.Equal(e.Date) &&
					inEntries[j].Desc == e.Desc {
					//fmt.Println("match:", inEntries[j].String())
					outEntries = append(outEntries, WioEntry{
						Currency:     e.Currency,
						TxType:       e.TxType,
						Date:         e.Date,
						Desc:         e.Desc,
						Amount:       e.Amount,
						FromCurrency: inEntries[j].Currency,
						FromAmount:   inEntries[j].Amount,
					})
					skipmap[j] = true
					continue outer
				} else {
					//fmt.Println("mismatch:", inEntries[j].String())
				}
			}
			return nil,
				errors.New("could not find matching currency exchange line: " + e.String())
		} else {
			outEntries = append(outEntries, e)
		}
	}
	return outEntries, nil
}

func wioToLedger(
	verbose bool,
	noVAT bool,
	accountMap map[string]string,
	filenames []string,
) error {
	var entries []ledger.LedgerEntry

	for _, filename := range filenames {
		wioEntries, err := getWioEntries(filename, verbose)
		if err != nil {
			return err
		}

		wioEntries, err = processCurrencyExchanges(wioEntries)
		if err != nil {
			return err
		}

		for _, e := range wioEntries {
			sub, err := currencyToSubAccount(e.Currency)
			if err != nil {
				return err
			}

			if verbose {
				fmt.Fprintf(os.Stderr, "transaction type: %s\n", e.TxType)
			}

			var entry ledger.LedgerEntry
			if e.FromCurrency != "" {
				entry = ledger.LedgerEntry{
					Date: e.Date,
					Name: e.TxType + " " + e.Desc,
				}
			} else {
				entry = ledger.LedgerEntry{
					Date: e.Date,
					Name: e.Desc,
				}
			}

			wioAccount := wioAccountBase + sub
			if e.FromCurrency != "" {
				fromSub, err := currencyToSubAccount(e.FromCurrency)
				if err != nil {
					return err
				}
				wioFromAccount := wioAccountBase + fromSub
				entry.Accounts = append(entry.Accounts, ledger.LedgerAccount{
					Name:      wioAccount,
					Amount:    e.Amount,
					Commodity: e.Currency,
				})
				entry.Accounts = append(entry.Accounts, ledger.LedgerAccount{
					Name:      wioFromAccount,
					Amount:    e.FromAmount,
					Commodity: e.FromCurrency,
				})
			} else {
				if e.Amount > 0.0 { // in
					account, calcVAT, err := getAccount(e.TxType, e.Desc, accountMap)
					if err != nil {
						return err
					}
					if calcVAT {
						return errors.New("calculate VAT not implemented for incoming transactions")
					}
					entry.Accounts = append(entry.Accounts, ledger.LedgerAccount{
						Name:      wioAccount,
						Amount:    e.Amount,
						Commodity: e.Currency,
					})
					entry.Accounts = append(entry.Accounts, ledger.LedgerAccount{
						Name: account,
					})
				} else { // out
					account, calcVAT, err := getAccount(e.TxType, e.Desc, accountMap)
					if err != nil {
						return err
					}
					if !calcVAT || noVAT {
						// normal entry without VAT calculation
						entry.Accounts = append(entry.Accounts, ledger.LedgerAccount{
							Name:      account,
							Amount:    -e.Amount,
							Commodity: e.Currency,
						})
						entry.Accounts = append(entry.Accounts, ledger.LedgerAccount{
							Name: wioAccount,
						})
					} else {
						// entry with VAT calculation
						entry.Accounts = append(entry.Accounts, ledger.LedgerAccount{
							Name:      account,
							Amount:    -e.Amount / (100.0 + vatRate) * 100.0,
							Commodity: e.Currency,
						})
						entry.Accounts = append(entry.Accounts, ledger.LedgerAccount{
							Name:      "Liabilities:VAT",
							Amount:    -e.Amount / (100.0 + vatRate) * vatRate,
							Commodity: e.Currency,
						})
						entry.Accounts = append(entry.Accounts, ledger.LedgerAccount{
							Name:      wioAccount,
							Amount:    e.Amount,
							Commodity: e.Currency,
						})
					}
				}
			}

			entries = append(entries, entry)
		}
	}

	accountsMap := make(map[string]bool)
	commoditiesMap := make(map[string]bool)
	for _, entry := range entries {
		for _, account := range entry.Accounts {
			accountsMap[account.Name] = true
			if account.Commodity != "" {
				commoditiesMap[account.Commodity] = true
			}
		}
	}

	// print
	if len(commoditiesMap) > 0 {
		var commodities []string
		for c := range commoditiesMap {
			commodities = append(commodities, c)
		}
		sort.Strings(commodities)
		for _, c := range commodities {
			fmt.Printf("commodity %s\n", c)
		}
		fmt.Println()
	}
	if len(accountsMap) > 0 {
		var accounts []string
		for a := range accountsMap {
			accounts = append(accounts, a)
		}
		sort.Strings(accounts)
		for _, a := range accounts {
			fmt.Printf("account %s\n", a)
		}
	}
	for _, entry := range entries {
		fmt.Println()
		entry.Print()
	}

	return nil
}

func parseAccountMap(filename string) (map[string]string, error) {
	m := make(map[string]string)
	buf, err := os.ReadFile(filename)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(buf, &m); err != nil {
		return nil, err
	}
	return m, nil
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "%s: error: %s\n", os.Args[0], err)
	os.Exit(1)
}

func usage() {
	fmt.Fprintf(os.Stderr, "usage: %s statement.csv [...]\n", os.Args[0])
	os.Exit(2)
}

func main() {
	accountMapFile := flag.String("account-map", "account-map.json", "Read account map from file")
	verbose := flag.Bool("v", false, "Be verbose")
	noVAT := flag.Bool("novat", false, "Disable VAT calculation")
	flag.Parse()
	if flag.NArg() < 1 {
		usage()
	}
	accountMap, err := parseAccountMap(*accountMapFile)
	if err != nil {
		fatal(err)
	}
	if err := wioToLedger(*verbose, *noVAT, accountMap, flag.Args()); err != nil {
		fatal(err)
	}
}
