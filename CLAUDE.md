# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project Overview

wio-to-ledger is a Go CLI tool that converts CSV bank statements from Wio Bank (wio.io) into Ledger CLI (ledger-cli.org) format for command-line double-entry accounting. The tool processes bank transactions, handles multi-currency exchanges, calculates VAT (5% rate), and maps transaction descriptions to accounting categories via a JSON configuration file.

## Build and Run Commands

```bash
# Install the binary locally
make

# Or manually install
go install -v ./...

# Install directly from GitHub
go install github.com/frankbraun/wio-to-ledger/cmd/wio-to-ledger@latest

# Run the tool
wio-to-ledger statement.csv [more-statements.csv ...]

# Run with custom account mapping file
wio-to-ledger -account-map custom-map.json statement.csv

# Run with verbose output (shows intermediate processing)
wio-to-ledger -v statement.csv

# Disable VAT calculation for all transactions
wio-to-ledger -novat statement.csv
```

## Architecture

### Single-File Design

The entire application logic resides in `cmd/wio-to-ledger/wio-to-ledger.go`. This is intentional for simplicity.

### Core Data Flow

1. **CSV Parsing**: `getWioEntries()` reads Wio Bank CSV files, skipping the header row, and extracts: currency, transaction type, date, description, amount
2. **Currency Exchange Matching**: `processCurrencyExchanges()` pairs currency exchange transactions that occur on the same date with matching descriptions, consolidating two separate CSV lines into a single `WioEntry` with `FromCurrency` and `FromAmount` fields
3. **Account Mapping**: `getAccount()` determines target Ledger accounts using either hardcoded rules (for fees) or the external JSON account map file
4. **Ledger Conversion**: `wioToLedger()` generates Ledger entries with proper double-entry bookkeeping

### Transaction Types and Mapping

- **Fees**: Automatically mapped to expense accounts with VAT calculation
  - Foreign exchange/SWIFT fees → `Expenses:Banking:Fees`
  - Subscription fees → `Expenses:Banking:Subscription`
- **Currency exchanges**: Matched pairs create entries between `Assets:Checkings:Wio:Currency1` and `Assets:Checkings:Wio:Currency2`
- **Other transactions**: Require entries in `account-map.json` (JSON file mapping description strings to account names)

### VAT Handling

The tool splits 5% UAE VAT from certain outgoing transactions (fees, subscriptions) into separate `Liabilities:VAT` postings. The VAT calculation applies to amounts that include VAT, extracting the base amount and tax separately. Use the `-novat` flag to disable VAT calculation entirely and treat all transactions as simple entries without VAT splitting.

### Account Structure

All Wio accounts follow the pattern `Assets:Checkings:Wio:{Currency}` where currency is mapped:
- AED → Dirham
- USD → Dollar

New currencies require updating `currencyToSubAccount()`.

## Dependencies

The project uses `github.com/frankbraun/ledger-go` for Ledger format generation (`LedgerEntry`, `LedgerAccount` types).
