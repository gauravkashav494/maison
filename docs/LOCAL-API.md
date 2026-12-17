# Local API for the EcomVision Sync Agent

Our **sync agent** is installed on the shop PC that runs your software. It has a small API on that
PC. **Your software calls it** to send its products, stock and customers, and to get the web
orders. The agent handles every sign-in and all the internet traffic to the online store. Your
software needs no key, no account and no internet access, and has no API of its own to build.

```
Your software  -- GET / POST (this PC only) -->  EcomVision agent  -- internet -->  Online store
```

| Data | Your call |
|---|---|
| Product master (with variants and opening stock) | `POST /products` |
| Stock levels, with why each one changed | `POST /stock` |
| Customer master | `POST /customers` |
| Order fulfilment (dispatched, tracking) | `POST /order-status` |
| Web orders, new and changed | `GET /orders`, then `POST /orders/received` |
| Products added on the online store | `GET /online-products`, then `POST /online-products/received` |
| Customers who signed up online | `GET /online-customers`, then `POST /online-customers/received` |
| Is the sync working? | `GET /status` |

The agent syncs with the online store every 5 minutes. What you send is saved on the PC at once
and reaches the store at the agent's next sync. What you get is what the store had at the agent's
last sync.

---

## 1. General rules

- **Address:** `http://127.83.66.1:8766/ecom/v1`. It is the same in every shop and never
  changes, so set it once in your software. `127.83.66.1` is not a typo: like `127.0.0.1`, every
  address starting with `127.` is the PC itself, and the agent has this one to itself, so another
  program on port 8766 can't get in its way. It answers only programs on that PC, so your software
  must run its sync on the PC where the agent is installed.
- **No key:** there is no API key or password to send. The agent signs in to the online store with
  its own code, which the shop entered when it installed the agent.
- **Only your program:** the store can name the program allowed to call the agent, e.g.
  `MSACCESS.EXE`. Any other program on the PC then gets `403` with an `error` naming both, and
  the store sees which program was refused. `GET /health` always answers. Tell the store the
  name of the `.exe` that makes the calls; if your sync runs from a SQL Server job, PowerShell or
  a separate tool, that is the program to allow, not the main billing program.
- **Format:** JSON, UTF-8. Every `POST` must have the header `Content-Type: application/json` and a
  body like `{"items": [ ... ]}`: a list, even for one record.
- **Size:** at most 1000 items and 10 MB a call. Split a longer list into several calls.
- **Dates:** ISO 8601 with the time zone, e.g. `2026-11-23T14:05:00+05:30`.
- **Money:** a number in rupees with at most two decimals (`499.5`, not `"₹499.50"`).
- **Quantities:** whole numbers.
- **IDs:** `external_id` is your own primary key for the record (item code, party ID…). It must
  never change and never be reused.
- **Don't send an `Origin` header.** The agent refuses calls from web pages, and web pages are
  recognised by it. Desktop programs, MS Access (VBA `MSXML2.ServerXMLHTTP`), .NET, PowerShell and
  curl don't send one.

### Answers

| Status | Means | What to do |
|---|---|---|
| `202` `{"result": "accepted", "items": 3}` | Saved on the PC. It reaches the store at the next sync | Nothing |
| `200` | A `GET`'s list | Read `items` |
| `403`, `404`, `413`, `415`, `422` `{"error": "..."}` | The call is wrong, and `error` says why. A `403` naming programs means the store allows a different program to call | Fix the call, or ask the store to allow your program; sending it again won't help |
| No answer (connection refused) | The agent isn't installed or isn't running | Keep what you were sending and try again on your next sync |
| `GET /health` answers, but not with `"software": "EcomVision Sync Agent"` | Something other than the agent answers there | Send nothing. Show "EcomVision agent not reachable" and try again on your next sync. The agent reports this to the store too |

### When to call

The simplest way is a sync every few minutes (5 is plenty) that does:

0. `GET /health`, and go on only if it answers `"software": "EcomVision Sync Agent"` (section 9). Otherwise keep everything for the next sync.
1. `GET /orders`, save each order, then `POST /orders/received`.
2. The same for `GET /online-products` and `GET /online-customers`.
3. `POST` your products, customers, stock changes and fulfilment.

You may also send a change at once (a sale at the counter, say) as well as on the timer.

Sending the same thing twice is harmless. Products and customers that haven't changed since the
store last had them are skipped by the agent, so you may send the **whole list** every time
rather than track what changed. The calls are sent to the store in the order you made them.

---

## 2. Product master: `POST /products`

```json
{
  "items": [
    {
      "external_id": "1001",
      "name": "Lux Soap 100 g",
      "brand": "Lux",
      "category": "Bath & Body",
      "category_2": "Soaps",
      "mrp": 50.00,
      "tax_rate": 18,
      "hsn_code": "3401",
      "price_incl_tax": 45.00,
      "price_excl_tax": 38.14,
      "sku": "SOAP-LUX-100",
      "unit": "pcs",
      "on_hand": 120,
      "variants": []
    },
    {
      "external_id": "2040",
      "name": "Cotton T-Shirt",
      "brand": "Acme",
      "category": "Men",
      "category_2": "T-Shirts",
      "category_3": "Sale",
      "mrp": 699.00,
      "tax_rate": 5,
      "hsn_code": "6109",
      "price_incl_tax": 499.00,
      "price_excl_tax": 475.24,
      "sku": "TEE",
      "unit": "pcs",
      "variants": [
        {"options": {"Colour": "Black", "Size": "M"}, "sku": "TEE-BLK-M", "price_incl_tax": 499.00, "price_excl_tax": 475.24, "on_hand": 8},
        {"options": {"Colour": "Black", "Size": "L"}, "sku": "TEE-BLK-L", "price_incl_tax": 549.00, "price_excl_tax": 522.86, "on_hand": 10}
      ]
    }
  ]
}
```

The fields follow the online store's product form, so each one is easy to find there.

| Field | Required | On the product form | Notes |
|---|---|---|---|
| `external_id` | yes | (not shown: the link to your record) | Your item's primary key |
| `name` | yes | Details → Name | |
| `brand` | no | Details → Brand | A name, not an ID |
| `category` | yes when any category is sent | Details → Category | The item's category, a name, not an ID: `Men` |
| `category_2` | no | Details → Child category | A child category of `category`: `Shirts` under `Men`. Becomes the item's main category |
| `category_3` | no | Details → Category tag 1 | Any other category the item is also listed under: `Sale`. Independent of the others |
| `category_4` | no | Details → Category tag 2 | One more category the item is also listed under: `Winter Wear`. Independent of the others |
| `mrp` | no | Pricing → MRP | Including GST, as printed on the pack. Shown as the struck-out price when it is higher than the selling price |
| `tax_rate` | recommended | Pricing → Tax | GST %: 0, 5, 12, 18, 28 or 40 |
| `hsn_code` | recommended | Pricing → HSN code | GST classification of the goods: 4, 6 or 8 digits, e.g. `6109` or `61091000`. Printed on the tax invoice |
| `price_incl_tax` and/or `price_excl_tax` | yes, at least one | Pricing → Price incl. tax / Price excl. tax | Selling price, as your software holds it: `price_incl_tax` including GST, `price_excl_tax` before GST, or **both** if you keep both. The online store converts with the item's `tax_rate` (see the notes below the table) |
| `sku` | no | Pricing → SKU / Barcode | Item code or barcode, if your software has one; unique across all items **and** variants when given. Items, their stock and order lines are matched by `external_id`, so an item needs no SKU |
| `unit` | no | (not on the form) | pcs, kg, box… |
| `on_hand` | recommended for a new item | Initial stock | The quantity in hand: a whole number, never negative. Sends a new item's opening stock, so it goes online with the right quantity straight away. For an item with variants, give it on each variant instead. See the stock notes below |
| `variants` | no | Pricing → Variants | Only for items sold in sizes or colours. Each variant, in the form's column order: 1 to 5 `options`, its own unique `sku` (required: a variant is matched by it), an optional `hsn_code` (only when the variant is different goods), an optional `price_incl_tax` and/or `price_excl_tax` (the item's price when left out) and `on_hand` |

Whether an item is shown online is decided on the online store, so there is no "active" field to
send. Images and descriptions are managed there too.

**Prices.** Send the prices your software keeps for each item and variant:

```json
{"tax_rate": 18, "price_incl_tax": 45.00, "sku": "SOAP-LUX-100"}
{"tax_rate": 5, "price_excl_tax": 200.00, "sku": "OIL-MUST-1L"}
{"tax_rate": 5, "price_incl_tax": 499.00, "price_excl_tax": 475.24, "sku": "TEE"}
```

- **Only one of them:** the online store works out the other from `tax_rate`.
- **Both:** both are kept as you send them. If they don't agree with the tax rate (499.00 vs
  475.24 at 5% agree; 100 vs 90 at 18% don't), the online store keeps the one it sells by and
  works out the other.
- Use two decimals, as on your bill. Don't send a price for a variant that sells at the item's
  price.

**Categories.** These are the four category boxes on the product form:

- `category` (required whenever you send any category): the item's category, e.g. `Men`.
- `category_2`: a child category of `category`, e.g. `Shirts` under `Men`. The online store finds
  it under `category` and creates it there if it doesn't have it yet. The item's main category is
  `category_2` when given, else `category`.
- `category_3` and `category_4`: two more categories the item is also listed under, e.g. `Sale` or
  `Winter Wear`. Each is independent: any category, not tied to `category` or to each other.

The online store finds each by name and creates any it doesn't have. Categories are read only
while the item has no category online; after that, staff choose them on the online store.

**Stock.** `on_hand` here is the full quantity in hand, with the same rules as `POST /stock`
(section 3). It is set as soon as the store has the item and shown in its stock history as "From
local system". Use `POST /stock` for every later change, because it carries the reason.

---

## 3. Stock levels: `POST /stock`

The quantity in hand of each item and variant whose stock changed, with why. It works like the
**Inventory → Stock levels** screen on the online store, where staff adjust stock as stock
received, a customer return, damaged or lost, or a stock count. The reason you send is shown the
same way in the store's stock history.

```json
{
  "items": [
    {"item_external_id": "1001", "on_hand": 120, "reason": "received", "note": "GRN-2231"},
    {"item_external_id": "2040", "sku": "TEE-BLK-M", "on_hand": 8, "reason": "sale", "note": "Bill 55012"},
    {"item_external_id": "2040", "sku": "TEE-BLK-L", "on_hand": 0, "reason": "count", "note": "Monthly stock count"},
    {"item_external_id": "3100", "on_hand": 14, "reason": "damaged", "note": "2 broken in transit"},
    {"item_external_id": "3205", "on_hand": 6, "reason": "returned", "note": "Credit note CN-118"}
  ]
}
```

| Field | Required | Notes |
|---|---|---|
| `item_external_id` | yes | The item's `external_id` (your product id). Stock is matched by it. One row per item, or for an item with variants one row per **variant** |
| `sku` | for a variant | The **variant's** SKU, so we know which variant. Not needed for an item without variants |
| `on_hand` | yes | The **full quantity in hand now**: a whole number, never negative. Not the change |
| `reason` | recommended | Why it last changed (table below) |
| `note` | no | Up to 255 characters, e.g. the GRN, bill or credit-note number. Shown beside the change |

**Reasons** (the same as the online store's Adjust stock screen, plus counter sales):

| `reason` | Use it for | Shown online as |
|---|---|---|
| `sale` | A sale at the counter or a bill in your software | Sold in shop |
| `received` | A purchase or goods received | Stock received |
| `returned` | Goods a customer brought back | Customer return |
| `damaged` | Damaged, expired, lost or written off | Damaged or lost |
| `count` | A physical stock count or a manual correction | Stock count |
| empty or left out | Anything else | From local system |

Any other value is refused, so send `null` rather than a reason of your own.

**Stock rules:**

- **`on_hand` is always the whole quantity.** The online store works out the difference from the
  last level it had and records that, with your reason. So a missed or repeated row never makes the
  stock wrong.
- **Several changes between two syncs:** send the latest level with the reason of the latest
  change, or one row per change in the order they happened.
- **Reduce stock as soon as you save a web order**, in the same transaction (section 6). `on_hand`
  must already exclude web orders you have saved, or the same stock is sold twice. Don't send a
  row for that change alone: the online store already took it off.
- **Put stock back for a cancelled web order** (section 6), also without a row of its own.
- Sending every item's stock once a day is a good way to correct any drift.

---

## 4. Customer master: `POST /customers`

```json
{
  "items": [
    {"external_id": "311", "name": "Priya Sharma", "phone": "9876543210", "email": "priya@example.com"}
  ]
}
```

| Field | Required | Notes |
|---|---|---|
| `external_id` | yes | Your party or customer primary key |
| `name` | yes | |
| `phone` | phone or email | 10-digit Indian mobile preferred |
| `email` | phone or email | |

Customers are matched with online-store accounts by phone, or else by email.

---

## 5. Order fulfilment: `POST /order-status`

When web orders are packed and dispatched from your software, send their new status so the
customer sees it, with tracking, online.

```json
{
  "items": [
    {"number": "EFS-261123-K7QM", "status": "shipped", "carrier": "BlueDart", "tracking_number": "BD123456789", "note": "Packed in 1 box"}
  ]
}
```

- `status` is one of `processing`, `shipped`, `out_for_delivery`, `delivered`, `cancelled`. Status
  moves forward only: confirmed → processing → shipped → out_for_delivery → delivered, or →
  cancelled before dispatch.
- Send only orders that came from the online store (from `GET /orders`).
- The tax invoice number is issued by the online store when the order is shipped, and comes back
  to you in `GET /orders` (section 6).

---

## 6. Web orders: `GET /orders`, then `POST /orders/received`

`GET /orders` lists every web order waiting for your software: new orders, and orders you already
have that changed online afterwards (cancelled, invoice number issued, shipped…).

```json
{
  "items": [
    {
      "number": "EFS-261123-K7QM",
      "local_id": null,
      "placed_at": "2026-11-23T13:58:41+05:30",
      "status": "confirmed",
      "cancellation_reason": null,
      "invoice_number": null,
      "customer": {"external_id": "311", "name": "Priya Sharma", "phone": "9876543210", "email": "priya@example.com"},
      "shipping_address": {"name": "Priya Sharma", "line1": "Flat 4, Green Park", "line2": "Baner Road", "city": "Pune", "state": "Maharashtra", "postal_code": "411045", "country": "India"},
      "payment_method": "cod",
      "payment_status": "pending",
      "prices_include_tax": true,
      "subtotal": 1044.00,
      "discount": 0.00,
      "coupon_code": null,
      "coupon_type": null,
      "coupon_value": null,
      "shipping_cost": 0.00,
      "tax": 101.65,
      "total": 1044.00,
      "notes": "Please call before delivery",
      "lines": [
        {"item_external_id": "2040", "sku": "TEE-BLK-L", "name": "Cotton T-Shirt (Black / L)", "hsn_code": "6109", "qty": 1, "price": 549.00, "tax_rate": 5, "tax": 26.14, "total": 549.00},
        {"item_external_id": "1001", "sku": "SOAP-LUX-100", "name": "Lux Soap 100 g", "hsn_code": "3401", "qty": 11, "price": 45.00, "tax_rate": 18, "tax": 75.51, "total": 495.00}
      ]
    }
  ]
}
```

- `number` is the online order number, e.g. `EFS-261123-K7QM`: the store's prefix (2 to 5 letters
  or digits), the date as YYMMDD, and 4 random characters. It is at most 20 characters long and
  unique within the store. Keep it as text: it is how you find the order again.
- `local_id` is `null` for an order you haven't confirmed yet, and your own id for one you have.
- `status` is one of `confirmed`, `processing`, `shipped`, `out_for_delivery`, `delivered`,
  `cancelled`. `cancellation_reason` says why, when cancelled.
- `invoice_number` is the store's tax invoice number, issued when the order is shipped.
- `customer.external_id` is filled in when the shopper is already in your customer master.
  Otherwise it is `null`: create the customer, or use a "Web customer" account, as you prefer.
- `payment_method` is `cod`, `upi`, `card`, `netbanking` or `wallet`.
- `discount` is the promo code's saving. When a code was used, `coupon_code` names it and
  `coupon_type` (`percent` or `fixed`) with `coupon_value` give its offer, e.g. `percent` / `10` for
  10% off. All three are `null` without a code.
- Each line's `hsn_code` is the item's (or the variant's) HSN code at the time of the order.
- `prices_include_tax` says how this order's prices are given: `true` when each line's `price` and
  `total` include GST, `false` when GST (`tax`) is added on top. It is the online store's setting, so
  it can differ from how your software holds prices.
- Match each line to your item by `item_external_id`, and to the variant by `sku` for variant
  items. `sku` is empty for an item you sent without one.

**What to do with each order**, found by `number`:

1. **You don't have it:** save it as a sale or order and **reduce stock** for its lines, in one
   transaction.
2. **You have it:** update its status, invoice number and payment status. **When it becomes
   `cancelled`, put its stock back, once only.**

Then confirm what you saved, with your own id for each order:

```
POST /orders/received
```

```json
{"items": [{"number": "EFS-261123-K7QM", "local_id": "55012"}]}
```

- An order stays in `GET /orders` until the agent has passed your confirmation on, at its next
  sync. So you may see it again a few minutes later: find it by `number`, change nothing, and
  confirm it again. That is expected and harmless, and is why step 1 must check by `number` first.
- An order cancelled online before you ever got it is never listed.
- If an order can't be saved (an unknown item, the database locked…), don't confirm it. It stays
  listed, and you try again on your next sync.

---

## 7. Products added on the online store: `GET /online-products`, then `POST /online-products/received`

Staff can also add an item on the online store. It is listed here until you confirm it, and again
when a variant is added, removed or given a new SKU or options on the online store.

```json
{
  "items": [
    {
      "online_id": 87,
      "external_id": null,
      "name": "Ceramic Mug 350 ml",
      "brand": "Acme",
      "category": "Home",
      "category_2": "Kitchen",
      "category_3": "Gifts",
      "category_4": null,
      "is_active": true,
      "mrp": 599.00,
      "tax_rate": 12,
      "hsn_code": "6912",
      "price_incl_tax": 499.00,
      "price_excl_tax": 445.54,
      "sku": "MUG-CER-350",
      "variants": [
        {"options": {"Colour": "Red"}, "sku": "MUG-CER-350-R", "hsn_code": null, "price_incl_tax": 499.00, "price_excl_tax": 445.54, "is_active": true},
        {"options": {"Colour": "Blue"}, "sku": "MUG-CER-350-B", "hsn_code": null, "price_incl_tax": 499.00, "price_excl_tax": 445.54, "is_active": true}
      ]
    }
  ]
}
```

The fields are the ones `POST /products` uses (section 2), plus `online_id`, the online store's id
for the item, and `is_active`, whether it is shown online. `external_id` is your id for the item
once you have it, and `null` before. `sku` may be `null`. Stock is not given: the item starts at 0
in your software, and you send its stock with `POST /stock` as usual.

**What to do:**

1. Find the item: by `external_id` when it is given, else by `sku`.
2. **Not found:** add it, with its categories (create any you don't have) and variants.
3. **Found:** add any variants you don't have yet and update the options of those you have. Keep
   your own name, prices and stock: those are yours.

Then confirm, with your item's id (the `external_id` you use for it in `POST /products`):

```json
POST /online-products/received
{"items": [{"online_id": 87, "local_id": "4120"}]}
```

The online store links the item by it. Finding the item first means a repeat never adds it twice.

---

## 8. Customers who signed up online: `GET /online-customers`, then `POST /online-customers/received`

Each customer who registers on the online store is listed here until you confirm them, and again
when they change their name, email or phone there.

```json
{"items": [{"online_id": 512, "external_id": null, "name": "Asha Verma", "email": "asha@example.com", "phone": "9876500011", "is_active": true}]}
```

`email` or `phone` may be `null`, but not both. **What to do:**

1. Find the customer: by `external_id` when it is given, else by `phone`, else by `email`.
2. **Not found:** add them.
3. **Found:** update their name, email and phone (the online account is theirs to change).

Then confirm, with your customer's id (the `external_id` in `POST /customers`):

```json
POST /online-customers/received
{"items": [{"online_id": 512, "local_id": "620"}]}
```

Get products and customers before orders, so a web order's `customer.external_id` and each line's
`item_external_id` are usually already your ids.

---

## 9. Is it working? `GET /status` and `GET /health`

`GET /health` answers at once while the agent is running:

```json
{"ok": true, "software": "EcomVision Sync Agent"}
```

**Call it first on every sync.** Only an answer with `"software": "EcomVision Sync Agent"` is the
agent. With no answer (the agent isn't installed or the PC is starting up) or any other answer,
send nothing and try again on your next sync; what you were sending stays waiting in your
software. If something keeps the agent from its address, the store's panel shows the shop which
program it is.

`GET /status` says how the agent's last sync with the online store went, so your software can
show it (e.g. "Online store: synced 2 minutes ago"):

```json
{"last_sync": "2026-11-23T14:05:00+05:30", "ok": false, "message": "Sync finished with 1 problem.", "errors": ["stock 3100: no product with external_id 3100"]}
```

`last_sync` is `null` until the agent has synced once. `errors` names any record the online store
refused, and why: fix it in your software and send it again.

---

## 10. Checklist before going live

- [ ] Your sync runs on the PC where the agent is installed, and calls `http://127.83.66.1:8766/ecom/v1`
      with `Content-Type: application/json`, no `Origin` header, at most 1000 items a call.
- [ ] Every record has a fixed `external_id`, and every variant has a unique `sku`.
- [ ] `POST /products` gives `category` whenever it gives any category, `category_2` only as a child
      of `category`, and `category_3` / `category_4` as any other categories the item is listed under.
- [ ] A new item is sent with its `on_hand` (or each variant's).
- [ ] `POST /stock` has one row per item by `item_external_id` (plus the variant's `sku` for each
      variant), `on_hand` is the full quantity, `reason` is one of `sale`, `received`, `returned`,
      `damaged`, `count` or empty, and `on_hand` already excludes saved web orders.
- [ ] A web order is found by `number` first, so seeing it again never saves it twice; a new one
      reduces stock in the same transaction; a cancelled one restocks exactly once.
- [ ] Each saved order, product and customer is confirmed with its `local_id`.
- [ ] Products and customers made online are found first (by `external_id`, then SKU, or phone and
      email), so a repeat never adds them twice.
- [ ] Each sync starts with `GET /health` and goes on only when it answers `"software": "EcomVision Sync Agent"`.
- [ ] When the agent doesn't answer, nothing is lost: your software sends it again on its next sync.
- [ ] Send us a sample of each `POST` body from your real data, so we can test before the shop goes
      live.
