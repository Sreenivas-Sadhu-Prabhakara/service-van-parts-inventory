# Service-Van Parts Inventory

Per-van stock for a multi-van service firm, worked out by replaying movements rather than
stored as a number somebody has to keep right.

Part of [Open MSME](https://sreenivas-sadhu-prabhakara.github.io/openmsme/) — free, offline tools
for micro and small businesses in India and the Philippines.
Explainer: <https://sreenivas-sadhu-prabhakara.github.io/service-van-parts-inventory/>

## What it does

A technician runs out of a capacitor halfway through a call and goes back for it. That second trip
costs an hour, and the owner cannot say what any van is carrying without walking out to it.

This keeps the store and every van in one register.

- **Movements, not quantities.** Six things can happen to a part: it is **received** from a
  supplier, **issued** from the store onto a van, **used on a job**, **returned** to the store,
  **transferred** van to van, or **written off**. Every balance in the tool — store, each van, each
  part — is produced by replaying those movements in the order they were recorded. There is no
  stored per-van quantity anywhere in the data file, so there is no second copy of the truth to go
  out of step.
- **Append-only.** Entries are never edited and never deleted. A mistake is corrected by recording a
  new entry that supersedes the original; both stay in the register, the superseded one struck
  through, and the balances follow the correction because they are replayed. The day something
  happened and the moment it was written down are separate fields, both kept and both shown.
- **Stock cannot go negative.** A consumption larger than the van holds is not a state the business
  can be in — it means a transfer, a receipt or an issue was never written down, or the wrong van
  was picked. The tool refuses to record it and says which van, which part, what was on hand and how
  short it is. A file edited outside the tool that already contains such a sequence is reported the
  same way: the shortfall is named and the balance is **withheld**, never clamped to nought and never
  shown as a negative stock level.
- **Reorder levels per van, per part.** The HVAC technician and the electrician carry different
  things, so one firm-wide level is no use to either. A part with **no level set in that van** reads
  as *no level set* and is listed as a part the tool is not watching. It is never reported as having
  enough — that silence is the second trip.
- **Purchase orders that show their working.** Every suggested quantity is *target − on hand − what
  is already outstanding on an open order*, with all three terms printed beside the line, so the same
  shortfall is never ordered twice. A line ordered for a part with no level set says on its face that
  nothing checked it.
- **Scan a part.** A barcode scanner that plugs in as a keyboard types the part code into the scan
  box; so does a person. The code is resolved against the parts list and a miss says *this code is
  not in this tool's parts list* — never a blank screen that reads like "nothing to worry about".
- **Bin labels.** A Code 128 barcode of the part code, with the part name and that van's reorder
  level above it, as an SVG you print at 100%.
- **Jobs.** What each job consumed and what those parts cost on the day they were fitted.

## Who it's for

Appliance, HVAC, electrical, plumbing and lift service firms in **India** and the **Philippines**
running more than one van — the ones where the person who orders the spares is also the person who
answers the phone. Costs are kept in rupees or pesos, your choice, as whole paise or centavos.

It is useful from two vans upwards. With one van and one store it still works, and still tells you
what is on the van.

## The rules it implements

There is no statute behind van stock, and this tool cites none. These are **its own rules**, written
down so you can disagree with them, and every one of them is tested.

| Rule | What it means | Where it comes from |
|---|---|---|
| Balances are replayed, never stored | Every quantity is derived from the movement list; replaying twice gives the same answer | This tool's own rule |
| The register is append-only | No edit, no delete, no back-dating; a correction is a new entry that supersedes the original | This tool's own rule |
| Recording time ≠ event date | `occurredOn` is what you say happened; `recordedAt` is when the tool wrote it down | This tool's own rule |
| Physical stock cannot go negative | A movement that would take a location below nought is refused, naming the van and the shortfall | This tool's own rule |
| A shortfall is withheld, not clamped | An unreconciled balance shows no number and suggests no order quantity | This tool's own rule |
| Reorder level is per van and per part | No firm-wide level exists; a level of 0 is a real level, no level record is not | This tool's own rule |
| No level set ≠ enough stock | Reported as *no level set*, counted separately, never as sufficient | This tool's own rule |
| Reorder point is "at or below" | On hand ≤ level is below; above it is not | This tool's own convention, stated in the interface |
| Suggested quantity | target − on hand − outstanding on open orders, floored at nought; target is the top-up level if set, otherwise the reorder level | This tool's own rule |
| Over-receipt is refused | Receiving more than a line ordered is refused; record it as a plain receipt instead | This tool's own rule |
| Money is integer minor units | Paise or centavos; an amount with more decimals than the currency has is **refused, not rounded** | This tool's own rule |
| A job's parts cost | Quantity × the unit cost stamped on the movement when it was recorded — not today's price | This tool's own rule |
| Part codes | Printable ASCII only, so a code can always be put on a Code 128 label | Follows the symbology below |
| Barcode | Code 128, Code Set B — the symbology published as **ISO/IEC 15417** | See *Scope and accuracy* |

## Install and run

One binary, nothing outside the Go standard library. With Go 1.25 or later:

```sh
# build it once, then run the binary anywhere
go build -o service-van-parts-inventory .
./service-van-parts-inventory

# or run it straight from the source directory
go run .

# choose a different port or data file
./service-van-parts-inventory -addr 127.0.0.1:9000 -data ~/van-stock.json

# the checks
gofmt -l .
go vet ./...
go test ./...
```

Then open <http://127.0.0.1:20334/>. It binds to the loopback address, so it is not reachable from
your network unless you deliberately change `-addr`.

Start under **Parts, vans & data**: add your store and your vans (or take the starter layout of a
store and two vans and rename them), then add the parts your vans actually carry. There is no parts
list built in, and there is not going to be one — a list of part numbers invented by this tool would
be a list nobody stocks. Then set a reorder level for each part on each van, and record what is on
each van today as a receipt into the store followed by an issue onto the van.

## What it stores

One JSON file, at the path given by `-data`, printed when the tool starts and shown in the
interface. It holds your parts, your vans, your technicians' names, your reorder levels, your
purchase orders and every movement. It is written with owner-only permissions (0600) and written
atomically — to a temporary file in the same directory, then renamed into place — so an interrupted
write cannot corrupt what you already had. Back it up by copying that one file. Anyone who can read
that file on that machine can read all of it.

Nothing else leaves your machine. The interface is embedded in the binary, the tool binds to
loopback, and it makes **no outbound network call of any kind** — no account, no telemetry, no
analytics, no update check, no third-party script or font, and no connection to any supplier.

## Scope and accuracy

**The barcode encoder has not been tested against a physical scanner.** It implements Code 128 Code
Set B — the symbology published as ISO/IEC 15417 — from the rules as they are described in public
references, and `internal/vanstock/code128_test.go` verifies what can be verified without a scanner:
the 107-entry symbol table satisfies every structural rule of the symbology (element counts, module
counts, element widths one to four, an even number of bar modules per character, no two characters
sharing a pattern); five anchor patterns and a complete worked symbol match values computed outside
this program; the modulo-103 check character matches independently computed values; and everything
the encoder produces is read back correctly by a decoder that refuses a symbol with one module
flipped. **We did not buy a copy of the standard and we have no scanner to test against.** Print a
label and scan it with the reader you actually own before you rely on it — which you should do with
any label stock and any printer anyway.

**It knows only what you typed in.** A movement nobody recorded does not exist, and the tool says so
rather than guessing: it will refuse a consumption a van cannot cover instead of inventing the
missing transfer.

**It does not do these things, deliberately:**

- **No FIFO, FEFO, batch numbers or expiry dates.** A capacitor has no shelf life. If your stock
  does — food, medicines, sealed refrigerant with a dated certificate — use
  [fifo-fefo-batch-expiry-inventory](https://sreenivas-sadhu-prabhakara.github.io/fifo-fefo-batch-expiry-inventory/)
  instead, which is built for exactly that.
- **No demand forecasting.** The reorder level is a number you set, not one this tool predicts. For
  a shop working out *what* its par levels should be from its own sales history, see
  [khatam-reorder-predictor](https://sreenivas-sadhu-prabhakara.github.io/khatam-reorder-predictor/)
  and
  [par-level-reorder-supplier-order-pad](https://sreenivas-sadhu-prabhakara.github.io/par-level-reorder-supplier-order-pad/).
- **No barcode catalogue or price list.** This tool prints a label for a part code it already holds.
  Building a priced catalogue by scanning retail barcodes is
  [scancat-barcode-price-list](https://sreenivas-sadhu-prabhakara.github.io/scancat-barcode-price-list/).
- **No supplier ordering.** A purchase order is a sheet you print or export as CSV and send
  yourself. Nothing is transmitted anywhere.
- **No scheduling, invoicing or job costing beyond parts.** A job here is a reference you type and
  the parts booked against it. Labour, travel and invoicing are somebody else's job.
- **No multi-user or multi-device sync.** One file on one machine. Two people running two copies
  will produce two registers, and nothing will merge them.
- **No stock valuation method.** A part has one cost, and a movement keeps the cost the part had
  when it was recorded. There is no weighted average, no FIFO costing and no revaluation.

**It is not an accounting record.** The movement register is an operational record of stock, not a
book of account, and nothing in it has been designed against any accounting or tax requirement in
either market.

## Licence

MIT. See [LICENSE](LICENSE).
