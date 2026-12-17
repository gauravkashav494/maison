package main

// The sync between the shop software and EcomVision, done by the worker every cycle. The shop
// software never needs a key or an address of its own: it calls the agent on its own PC
// (localserver.go, docs/LOCAL-API.md), and the agent signs in to EcomVision with its token.
//
//   shop software  -- GET / POST (this PC) -->  agent  -- internet (its token) -->  EcomVision
//
// Each cycle:
//  1. what the shop software sent since the last cycle (the inbox, oldest first) goes to
//     EcomVision: products, stock, customers, fulfilment, and its confirmations of what it saved,
//     which link each record to its own id;
//  2. what is waiting for it (web orders, products made on the website, online sign-ups) is
//     fetched into the outbox, for it to get.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

func (e *Engine) agentDir() string { return filepath.Dir(e.StatePath) }

func (e *Engine) localCycle(message *string) error {
	// The service could not open its port (another program has it): the store's panel shows why.
	if data, err := os.ReadFile(filepath.Join(e.agentDir(), localProblemFile)); err == nil {
		if problem := strings.TrimSpace(string(data)); problem != "" {
			e.fail("%s", problem)
		}
	}
	e.step("sent", e.sendInbox)
	e.step("waiting", e.refreshOutbox)
	e.writeStatus(*message)
	return e.saveState()
}

// ---- 1. What the shop software sent ---------------------------------------------------------

// sendInbox sends each call the shop software made, in the order it made them. A call is removed
// once sent; when EcomVision can't be reached it stays, with every call after it, for the next
// cycle, so nothing is lost and the order is kept.
func (e *Engine) sendInbox() error {
	files, _ := filepath.Glob(filepath.Join(e.agentDir(), inboxFolder, "*.json"))
	sort.Strings(files)

	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		var call struct {
			List  string           `json:"list"`
			Items []map[string]any `json:"items"`
		}
		if json.Unmarshal(data, &call) != nil {
			e.fail("%s: not a call the agent can read; removed", filepath.Base(file))
			_ = os.Remove(file)
			continue
		}

		e.counts["sent."+call.List] += len(call.Items)
		switch call.List {
		case "products", "customers", "stock", "order_status":
			err = e.listHandler(call.List)(call.Items)
		case "orders_received":
			err = e.confirm("orders", "number", call.Items)
		case "online_products_received":
			err = e.confirm("products", "online_id", call.Items)
		case "online_customers_received":
			err = e.confirm("customers", "online_id", call.Items)
		default:
			e.fail("%s: unknown list %q; removed", filepath.Base(file), call.List)
		}
		if err != nil {
			return err
		}
		if err := os.Remove(file); err != nil {
			return err
		}
	}
	return nil
}

// listHandler sends what the shop software posted for one of its lists to EcomVision.
func (e *Engine) listHandler(name string) func([]map[string]any) error {
	switch name {
	case "products":
		return func(items []map[string]any) error {
			if err := e.sendChanged("products", "products", "external_id", mapEach(items, localProduct)); err != nil {
				return err
			}
			// An item's own on_hand (its opening stock, or its stock now) goes in as a stock push,
			// only once EcomVision has the product, so a new item doesn't sit at 0.
			return e.sendBatches("stock", "stock", "sku", e.productStock(items), map[string]string{})
		}
	case "customers":
		return func(items []map[string]any) error {
			return e.sendChanged("customers", "customers", "external_id", mapEach(items, localCustomer))
		}
	case "stock":
		// Not checked against what was sent: the same count with a new reason is still news, and
		// a repeated row changes nothing on EcomVision.
		return func(items []map[string]any) error {
			return e.sendBatches("stock", "stock", "sku", mapEach(items, localStock), map[string]string{})
		}
	default: // order_status
		return func(items []map[string]any) error {
			return e.sendChanged("order_status", "orders/status", "number", mapEach(items, localOrderStatus))
		}
	}
}

// confirm links what the shop software saved to its own ids: each item names a record it got
// from the outbox (by keyField) and its local_id for it. A record stays in the outbox until the
// next cycle, so the shop software may confirm it more than once: a record that is no longer
// waiting is skipped, not an error.
func (e *Engine) confirm(feed, keyField string, items []map[string]any) error {
	waiting := e.state.Waiting[feed]
	acks := []map[string]any{}
	for _, item := range items {
		key := text(item[keyField])
		record, known := waiting[key]
		if key == "" {
			e.fail("%s: a confirmation without %s", feed, keyField)
			continue
		}
		if !known {
			e.counts["confirmed_again."+feed]++
			continue
		}
		ack := map[string]any{"id": record.ID, "version": record.Version}
		if filled(item["local_id"]) {
			ack["external_id"] = strings.TrimSpace(text(item["local_id"]))
		}
		acks = append(acks, ack)
		delete(waiting, key)
	}
	e.counts["confirmed."+feed] += len(acks)
	return e.ackFeed(feed, acks)
}

// ---- 2. What is waiting for the shop software -----------------------------------------------

// refreshOutbox fetches what EcomVision has for the shop and writes it to the outbox, where the
// shop software gets it: web orders (new, or changed after it got them), products made on the
// website and online sign-ups. Each stays there until the shop software confirms it.
func (e *Engine) refreshOutbox() error {
	orders, err := e.fetchFeed("orders")
	if err != nil {
		return err
	}
	products, err := e.fetchFeed("products")
	if err != nil {
		return err
	}
	customers, err := e.fetchFeed("customers")
	if err != nil {
		return err
	}

	e.state.Waiting = map[string]map[string]feedRecord{"orders": {}, "products": {}, "customers": {}}
	record := func(row map[string]any) feedRecord {
		id, _ := number(row["id"])
		version, _ := number(row["version"])
		return feedRecord{ID: int64(id), Version: int64(version)}
	}

	// A web order cancelled before the shop software ever had it needs nothing from it: it is
	// confirmed here and never offered.
	outOrders := []map[string]any{}
	skipped := []map[string]any{}
	for _, row := range orders {
		number := text(row["number"])
		if number == "" {
			continue
		}
		if text(row["status"]) == "cancelled" && !filled(row["external_id"]) {
			r := record(row)
			skipped = append(skipped, map[string]any{"id": r.ID, "version": r.Version})
			continue
		}
		e.state.Waiting["orders"][number] = record(row)
		outOrders = append(outOrders, localOrderOut(row))
	}
	if err := e.ackFeed("orders", skipped); err != nil {
		return err
	}

	outProducts := []map[string]any{}
	for _, row := range products {
		r := record(row)
		e.state.Waiting["products"][fmt.Sprint(r.ID)] = r
		outProducts = append(outProducts, withOnlineID(localProductBody(row), r.ID))
	}
	outCustomers := []map[string]any{}
	for _, row := range customers {
		r := record(row)
		e.state.Waiting["customers"][fmt.Sprint(r.ID)] = r
		outCustomers = append(outCustomers, withOnlineID(localCustomerBody(row), r.ID))
	}

	e.counts["waiting.orders"] = len(outOrders)
	e.counts["waiting.online_products"] = len(outProducts)
	e.counts["waiting.online_customers"] = len(outCustomers)
	for name, items := range map[string][]map[string]any{"orders": outOrders, "online_products": outProducts, "online_customers": outCustomers} {
		if err := writeOutbox(e.agentDir(), name, map[string]any{"items": items}); err != nil {
			return err
		}
	}
	return nil
}

func withOnlineID(body map[string]any, id int64) map[string]any {
	body["online_id"] = id
	return body
}

// localOrderOut is a web order as GET /orders gives it: the whole order, plus what may change
// after the shop software has it. local_id is its own id once it has confirmed it (null before),
// so it knows whether to add the order or update its own.
func localOrderOut(order map[string]any) map[string]any {
	body := localOrderBody(order)
	body["local_id"] = order["external_id"]
	body["cancellation_reason"] = order["cancellation_reason"]
	body["invoice_number"] = order["invoice_number"]
	return body
}

// writeStatus leaves the cycle's outcome where the shop software can get it (GET /status).
func (e *Engine) writeStatus(message string) {
	errs := e.errors
	if errs == nil {
		errs = []string{}
	}
	if err := writeOutbox(e.agentDir(), statusFileName, map[string]any{
		"last_sync": e.now().Format(time.RFC3339), "ok": len(e.errors) == 0, "message": message, "errors": errs,
	}); err != nil {
		e.fail("status: %v", err)
	}
}

// sendChanged sends only items that differ from what EcomVision last accepted for that key.
func (e *Engine) sendChanged(name, endpoint, keyField string, items []map[string]any) error {
	sent := e.state.Sent[name]
	if sent == nil {
		sent = map[string]string{}
		e.state.Sent[name] = sent
	}
	pending := []map[string]any{}
	for _, item := range items {
		if key := text(item[keyField]); key != "" && sent[key] != itemHash(item) {
			pending = append(pending, item)
		}
	}
	return e.sendBatches(name, endpoint, keyField, pending, sent)
}

// ---- Local fields to EcomVision's --------------------------------------------------------------

func mapEach(items []map[string]any, shape func(map[string]any) map[string]any) []map[string]any {
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		if shaped := shape(item); shaped != nil {
			out = append(out, shaped)
		}
	}
	return out
}

// copyFields puts each named local field, when filled, under EcomVision's name for it, with
// money and quantities rounded as the sync API expects.
func copyFields(into, from map[string]any, fields map[string]string) {
	for local, field := range fields {
		if value, err := apiValue(field, from[local]); err == nil && value != nil {
			into[field] = value
		}
	}
}

// localProduct is GET /products' item as POST /api/sync/v1/products takes it. is_active and
// unit are not sent: whether a product shows online is EcomVision's.
func localProduct(item map[string]any) map[string]any {
	if !filled(item["external_id"]) {
		return nil
	}
	out := map[string]any{}
	copyFields(out, item, map[string]string{
		"external_id": "external_id", "name": "name", "brand": "brand", "category": "category",
		"category_2": "category_2", "category_3": "category_3", "category_4": "category_4",
		"mrp": "compare_at_price", "tax_rate": "tax_rate", "hsn_code": "hsn_code",
		"price_incl_tax": "price_incl_tax", "price_excl_tax": "price_excl_tax", "sku": "sku",
	})

	raw, _ := item["variants"].([]any)
	variants := []map[string]any{}
	for _, entry := range raw {
		local, ok := entry.(map[string]any)
		if !ok || !filled(local["sku"]) {
			continue
		}
		options := map[string]any{}
		if given, ok := local["options"].(map[string]any); ok {
			for name, value := range given {
				if filled(value) {
					options[strings.TrimSpace(name)] = strings.TrimSpace(text(value))
				}
			}
		}
		variant := map[string]any{"options": options}
		copyFields(variant, local, map[string]string{
			"sku": "sku", "hsn_code": "hsn_code", "price_incl_tax": "price_incl_tax", "price_excl_tax": "price_excl_tax",
		})
		variants = append(variants, variant)
	}
	if len(variants) > 0 {
		out["variants"] = variants
	}
	return out
}

// productStock is the stock GET /products gives, as stock rows matched by the item's own id: each
// variant's on_hand (with the variant's SKU) for an item sold in variants, else the item's own, so
// an item needs no SKU. Only for products EcomVision has accepted. No reason, so the stock history
// shows "From local system". A GET /stock row for the same item, read later in the cycle, wins.
func (e *Engine) productStock(items []map[string]any) []map[string]any {
	accepted := e.state.Sent["products"]
	out := []map[string]any{}
	add := func(id, sku, onHand any) {
		if stock := localStock(map[string]any{"item_external_id": id, "sku": sku, "on_hand": onHand}); stock != nil && stock["on_hand"] != nil {
			out = append(out, stock)
		}
	}
	for _, item := range items {
		id := item["external_id"]
		if _, ok := accepted[text(id)]; !ok || !filled(id) {
			continue
		}
		variants, _ := item["variants"].([]any)
		withSku := 0
		for _, entry := range variants {
			if variant, ok := entry.(map[string]any); ok && filled(variant["sku"]) {
				withSku++
				add(id, variant["sku"], variant["on_hand"])
			}
		}
		if withSku == 0 {
			add(id, nil, item["on_hand"])
		}
	}
	return out
}

func localCustomer(item map[string]any) map[string]any {
	if !filled(item["external_id"]) {
		return nil
	}
	out := map[string]any{}
	copyFields(out, item, map[string]string{"external_id": "external_id", "name": "name", "email": "email", "phone": "phone"})
	return out
}

// localStock is a GET /stock row as POST /api/sync/v1/stock takes it: the item by its own id
// (item_external_id), its SKU, or both; a variant by its SKU.
func localStock(item map[string]any) map[string]any {
	if !filled(item["sku"]) && !filled(item["item_external_id"]) {
		return nil
	}
	out := map[string]any{}
	copyFields(out, item, map[string]string{
		"item_external_id": "external_id", "sku": "sku", "on_hand": "on_hand", "reason": "reason", "note": "note",
	})
	return out
}

func localOrderStatus(item map[string]any) map[string]any {
	if !filled(item["number"]) {
		return nil
	}
	out := map[string]any{}
	copyFields(out, item, map[string]string{
		"number": "number", "status": "status", "carrier": "carrier", "tracking_number": "tracking_number", "note": "note",
	})
	if len(out) < 2 {
		return nil // a number alone says nothing
	}
	return out
}

// ---- Web orders to the shop software ----------------------------------------------------------

func shippingAddress(order map[string]any) map[string]any {
	return map[string]any{
		"name": order["shipping_name"], "line1": order["shipping_line1"], "line2": order["shipping_line2"],
		"city": order["shipping_city"], "state": order["shipping_state"], "postal_code": order["shipping_postal_code"],
		"country": order["shipping_country"],
	}
}

// localOrderBody is a feed order as POST /orders takes it (docs/LOCAL-API.md, section 5).
func localOrderBody(order map[string]any) map[string]any {
	lines := []map[string]any{}
	for _, line := range orderLines(order) {
		lines = append(lines, map[string]any{
			"sku": lineSku(line), "item_external_id": line["product_external_id"], "name": line["name"],
			"hsn_code": line["hsn_code"], "qty": line["qty"], "price": line["price"], "tax_rate": line["tax_rate"],
			"tax": line["tax"], "total": line["total"],
		})
	}
	return map[string]any{
		"number": order["number"], "placed_at": order["placed_at"], "status": order["status"],
		"customer": map[string]any{
			"external_id": order["customer_external_id"], "name": order["shipping_name"],
			"phone": order["phone"], "email": order["email"],
		},
		"shipping_address": shippingAddress(order),
		"payment_method":   order["payment_method"], "payment_status": order["payment_status"],
		"prices_include_tax": order["prices_include_tax"],
		"subtotal":           order["subtotal"], "discount": order["discount"],
		"coupon_code": order["coupon_code"], "coupon_type": order["coupon_type"], "coupon_value": order["coupon_value"],
		"shipping_cost": order["shipping_cost"], "tax": order["tax"], "total": order["total"],
		"notes": order["notes"], "lines": lines,
	}
}

// ---- Products and customers made on the website, to the shop software ------------------------

// localProductBody is a products-feed record as POST /products takes it (docs/LOCAL-API.md), in
// GET /products' own field names, so the shop software reads both the same way.
func localProductBody(product map[string]any) map[string]any {
	variants := []map[string]any{}
	raw, _ := product["variants"].([]any)
	for _, entry := range raw {
		if variant, ok := entry.(map[string]any); ok {
			variants = append(variants, map[string]any{
				"options": variant["options"], "sku": variant["sku"], "hsn_code": variant["hsn_code"],
				"price_incl_tax": variant["price_incl_tax"], "price_excl_tax": variant["price_excl_tax"],
				"is_active": variant["is_active"],
			})
		}
	}
	return map[string]any{
		"external_id": product["external_id"], "name": product["name"], "brand": product["brand"],
		"category": product["category"], "category_2": product["category_2"],
		"category_3": product["category_3"], "category_4": product["category_4"],
		"is_active": product["is_active"], "mrp": product["compare_at_price"], "tax_rate": product["tax_rate"],
		"hsn_code": product["hsn_code"], "price_incl_tax": product["price_incl_tax"],
		"price_excl_tax": product["price_excl_tax"], "sku": product["sku"], "variants": variants,
	}
}

func localCustomerBody(customer map[string]any) map[string]any {
	return map[string]any{
		"external_id": customer["external_id"], "name": customer["name"], "email": customer["email"],
		"phone": customer["phone"], "is_active": customer["is_active"],
	}
}
