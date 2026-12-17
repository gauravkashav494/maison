# Demo shop software

A stand-in for a shop's billing software. It makes the calls in
[docs/LOCAL-API.md](../../docs/LOCAL-API.md) to the sync agent on the same PC, so the agent can be
tested end to end before the real software's developer has built theirs. It is also a working
example for that developer: `demo_sync()` in `shop-lib.php` is the whole integration. It is not
part of the Laravel app and never runs on the live server.

## Run it

1. Install the agent on this PC with a setup code from the store's panel (Shop software sync).
   The agent answers the shop software at `http://127.83.66.1:8766/ecom/v1`, the same on every
   shop PC. There is nothing to configure: no address and no key.
2. From the project folder:

```
php tools/demo-shop/shop.php sync
```

That sends the shop's products, customers and stock to the agent, and saves the web orders, the
products made on the website and the online sign-ups the agent has waiting, then confirms them.
The agent passes it all on at its next cycle (every 5 minutes; restart its service to sync now).

The shop's data is kept in `tools/demo-shop/data.json`, created from sample data on first use:
an item with a SKU, one without, a T-shirt sold in two variants, and two customers.

## Play the shop

`php tools/demo-shop/shop.php <command>` does what staff do at the counter, and sends the change
to the agent at once. If the agent can't be reached, the change waits for the next `sync`.

| Command | What it does |
|---|---|
| `sync` | Gets what is waiting for the shop, sends what the shop has |
| `list` | Items, stock, customers and web orders |
| `sell ITM-1001 2` | A counter sale; the store shows "Sold in shop" |
| `receive ITM-2040 TEE-BLK-M 5 GRN-2231` | Goods received, with a note |
| `count ITM-1002 35` | A stock count: sets the quantity |
| `price ITM-1001 48` | A new price, including GST |
| `add "Steel Bottle 1 L" 349 BOTTLE-1L 20` | A new item: name, price, SKU, opening stock |
| `dispatch <order number> BlueDart BD123456789` | Ships a web order, with tracking |
| `deliver <order number>` | Marks it delivered |
| `reset` | Back to the sample data |

An item sold in variants takes the variant's SKU after the item id.

## What it does with what it gets

As LOCAL-API.md asks: a new web order is saved and its stock taken off together, and confirmed
with its own sale id. An order it already has (same number) is updated instead; a cancelled one
puts its stock back once. Products and customers made on the website are matched by SKU (or
phone, then email), added when new, and confirmed with the shop's own id. Something still
listed on the next sync is simply found again and confirmed again.
