# Store, payments and books

Listeners buy published tracks. Each artist is paid through **their own** account with a payment provider of their choice, the organization can add a **platform fee** on top, and every sale is kept in **double-entry books**. Odrerir never sees card or bank details.

## 1. Who does what

| Person | Page | What they do |
| --- | --- | --- |
| Org admin | **Store settings** | Choose the store currency (ISO 4217), the platform fee (none, a percentage, or a flat amount per purchase), which payment providers artists may use, and whether test payments are allowed. |
| Artist ("Sell music") | **Selling** | Connect their own provider account, give published tracks a title and price, see their sales, refund them. |
| Listener ("Buy music") | **Store**, **My purchases** | Buy a track on the provider's page; see their library and orders. |
| Admins, and groups allowed "Sales and books" | **Sales**, **Books** | Every sale, refunds, the trial balance, the journal (CSV export), fees owed by each artist, recording fee payments, checking the books. |

The three features are permissions (see [permissions.md](permissions.md)); "Sales and books" is allowed to nobody by default, so an organization can make an "Accountants" group for it.

## 2. Payment providers are plug-ins

Every provider implements one small Go interface (`internal/payments`):

| Method | Job |
| --- | --- |
| `Fields`, `Check`, `Live` | What the artist types in (for example a secret key), whether it is well formed, and whether it takes real money or is a test key. |
| `Start` | Open a checkout on the provider's own page and return its address. |
| `Confirm` | Ask the provider whether a checkout was paid (and capture it where the provider needs that). Safe to call any number of times. |
| `Refund` | Give the whole payment back, with an idempotency key so a retry cannot refund twice. |
| `NotificationRefs` | Read which checkout a provider notification is about. |

Shipped: **Stripe** (Checkout Sessions), **PayPal** (Orders v2, captured on confirmation), **Mollie** (Payments API), and **Test payments**, whose checkout page is part of Odrerir and moves no money. Adding a provider is one new package plus one line in `api.New`. Each provider lists the currencies it takes; only those whose decimals match ISO 4217 are listed (Stripe treats HUF and ISK differently, for example), so amounts are never off by a factor of 100.

An artist's settings are sealed with the server key (AES-256-GCM, bound to the account's id) the moment they are saved, and the secret ones are never sent back. Removing an account stops new sales and takes its tracks off sale, but keeps it, so past sales can still be refunded.

## 3. A purchase

1. The listener presses **Buy**. The server works out the price: the artist's price plus the platform fee (a percentage rounds half up to the nearest minor unit). It records an **order** with the price, the fee and a copy of the fee rule, so changing the fee later never changes a past sale.
2. The server opens a checkout with the artist's provider and sends the listener there. Card details are typed only on the provider's page, so Odrerir stays out of PCI DSS scope beyond the simplest level (SAQ A).
3. The order is confirmed when the listener comes back (`/pay/return/{order}`), when the provider sends a notification (`/api/v1/pay/notify/{account}`), and every minute in the background, in case neither happens.
4. **Nothing the browser or a notification says is trusted.** Confirming means the server asks the provider itself, over TLS, and checks that the amount, the currency and live/test mode match the order. A mismatch, or a second payment for a track the listener already owns, marks the order **Needs attention** for a person to refund; it is never booked.
5. Once paid, in one database transaction: the order is marked paid, the sale is booked, and the track goes into the listener's **library**. The database allows one paid order per listener and track.
6. The track key: the key service unwraps the track key and wraps it again to the listener's public key (the [security design](security-and-delivery.md), 7.2). For now this is a software key service with one key per organization; see [listening](listening.md).

Checkouts left unpaid for two days end as "Not paid".

## 4. Refunds

An artist (their own sales) or someone with "Sales and books" can refund a paid sale. The order moves to "refunding" first, so two refunds cannot run at once; then the provider refunds the full amount; then, in one transaction, every entry of the sale is reversed and the track leaves the listener's library. If the provider refuses, nothing changes.

## 5. The books

**Standards.** Double-entry bookkeeping; amounts in integer minor units with an ISO 4217 currency code; revenue recognised under **IFRS 15** (the same as US GAAP ASC 606 here). The listener buys the track from the artist, and the organization acts as the artist's **agent**: only the platform fee is the organization's income. The gross sale still passes through two clearing accounts, so the books show what each listener paid and how it split.

**Chart of accounts** (one set per organization, per currency, and separate test books for test payments):

| Code | Account | Type | Per artist |
| --- | --- | --- | --- |
| 1000 | Sales collected by artists | Asset (clearing) | Yes |
| 1100 | Platform fees due from artists | Asset | Yes |
| 1200 | Platform fees received | Asset | No |
| 2000 | Artists' share of sales | Liability (clearing) | Yes |
| 4000 | Platform fee income | Revenue | No |

**Entries.** A sale of a €9.90 track with a 10% fee (total €10.89):

| Entry | Debit | Credit |
| --- | --- | --- |
| Sale | 1000 Sales collected · artist €10.89 | 2000 Artists' share · artist €9.90; 4000 Platform fee income €0.99 |
| Kept by artist | 2000 Artists' share · artist €9.90; 1100 Fees due · artist €0.99 | 1000 Sales collected · artist €10.89 |

The money is in the artist's own provider account, so the second entry clears the gross amount and leaves what matters: the artist owes the organization €0.99, which is its income. When the artist pays it over, an admin records it under **Books → Platform fees due from artists**: debit 1200, credit 1100. A refund reverses both sale entries; if the fee had already been paid over, the artist's fee balance goes below zero (the organization owes it back).

**Nothing is ever changed or deleted.**
- The database refuses any update or delete of journal entries and lines (a trigger, for every role), and the server's database role has no update or delete rights on them either.
- Every entry must balance (debits equal credits, in one currency and one set of books), checked in Go before posting and by the database when the transaction commits.
- A mistake is undone with a **reversing entry**. Recorded fee payments can be reversed from the journal; sales are reversed only by refunding them, so the money really goes back. An entry can be reversed once.
- Entries are numbered without gaps per organization, and each entry stores the SHA3-256 hash of itself and the previous entry's hash. **Check the books** recomputes the whole chain and names the first entry that was changed, removed or put out of order.

**Reports.** Totals per currency (sales, fee income, whether debits equal credits), fees due per artist, the trial balance, and the journal, which downloads as CSV (one row per line, ISO 8601 dates, plain decimal amounts, with protection against spreadsheet formula injection) for an accountant's software.

## 6. Security

- Card and bank details never reach Odrerir. Provider API keys are sealed at rest and never shown again.
- Provider APIs are called only at public addresses (`safehttp`), so a provider setting cannot point the server at its own network.
- Notifications carry no session and are not trusted: they only say which order to look up, and always get the same answer, so they reveal nothing.
- Every price, title and amount is checked on the server; the browser's arithmetic is only a preview.
- Every step is in the activity log: settings, accounts, listings, orders started and paid, mismatches, refunds, fee payments, exports and checks.

### Post-quantum

| Part | Protection | Post-quantum? |
| --- | --- | --- |
| Ledger hash chain | SHA3-256 | Yes (hashes keep enough strength) |
| Sealed provider keys | AES-256-GCM | Yes |
| Browser to Odrerir | TLS 1.3 with X25519MLKEM768 | Yes |
| Odrerir to providers | TLS; X25519MLKEM768 is offered first, but the provider chooses | **Gap**: depends on each provider supporting hybrid key exchange |
| Provider notification signatures | Not relied on (the server asks the provider instead) | Not needed; the providers' own signatures are classical (HMAC or RSA) |
| Provider checkout pages | The provider's own TLS | **Gap**: outside Odrerir's control |

A future step could sign each ledger head with the organization's ML-DSA key, so a copy of the books can be checked away from the server.

## 7. Not yet

- **Sales tax and VAT.** Prices are taken as final. Taxes differ per country and per seller (and for digital goods in the EU, the buyer's country decides); a tax module would add tax lines to the order and the books, or use a provider's tax service.
- **Automatic fee collection.** Platform fees are owed by artists and recorded by hand when paid. Providers with marketplace features (Stripe Connect, PayPal partner fees, Mollie Connect) could take the fee out at checkout instead.
- **Partial refunds, discounts, bundles and subscriptions.**
- **Several currencies per store**, and exchange rates.
- **An HSM or KMS** for the key service that wraps track keys to buyers (a software key service does it for now; see [listening](listening.md)).
- **Provider fees** are not booked: the artist's provider deducts them from the artist's share.
