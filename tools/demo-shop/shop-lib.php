<?php

/*
 * Demo shop software, used by shop.php (the shop counter). A stand-in for a shop's real billing
 * software, for testing the sync agent end to end, and a working example for the software's
 * developer: demo_sync() makes the calls docs/LOCAL-API.md asks for, to the agent on this PC.
 * Not part of the Laravel app.
 *
 * Everything lives in data.json next to this file, created from the sample data on first use.
 */

date_default_timezone_set('Asia/Kolkata');

const DEMO_DATA = __DIR__.'/data.json';

/** Where the agent answers: this address on every shop PC. DEMO_AGENT_URL overrides it for testing. */
function demo_agent_url(): string
{
    return rtrim(getenv('DEMO_AGENT_URL') ?: 'http://127.83.66.1:8766/ecom/v1', '/');
}

/** The shop PC's clock, as every updated_at is stamped. */
function demo_now(): string
{
    return date('c');
}

/**
 * Runs $work on the data with the file locked, and saves what it leaves, so the agent's calls
 * and the shop counter never overwrite each other.
 */
function demo_transaction(callable $work): mixed
{
    $handle = fopen(DEMO_DATA, 'c+');
    flock($handle, LOCK_EX);
    $raw = stream_get_contents($handle);
    $data = $raw ? json_decode($raw, true) : demo_seed();

    $result = $work($data);

    ftruncate($handle, 0);
    rewind($handle);
    fwrite($handle, json_encode($data, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE));
    flock($handle, LOCK_UN);
    fclose($handle);

    return $result;
}

function demo_next_id(array &$data, string $kind, string $prefix): string
{
    $data['next'][$kind] = ($data['next'][$kind] ?? 1000) + 1;

    return $prefix.$data['next'][$kind];
}

/** Sample items: one sold by SKU, one with no SKU at all, one sold in variants. */
function demo_seed(): array
{
    $at = demo_now();
    $stock = fn (int $on, ?string $reason = 'count', ?string $note = 'Opening stock') => ['on_hand' => $on, 'stock_reason' => $reason, 'stock_note' => $note, 'stock_updated_at' => $at, 'stock_unsent' => true];

    return [
        'products' => [
            'ITM-1001' => [
                'external_id' => 'ITM-1001', 'name' => 'Lux Soap 100 g', 'brand' => 'Lux',
                'category' => 'Bath & Body', 'category_2' => 'Soaps', 'category_3' => null, 'category_4' => null,
                'is_active' => true, 'mrp' => 50.00, 'tax_rate' => 18, 'hsn_code' => '3401',
                'price_incl_tax' => 45.00, 'price_excl_tax' => 38.14, 'sku' => 'SOAP-LUX-100', 'unit' => 'pcs',
                'variants' => [], 'updated_at' => $at,
            ] + $stock(120),
            'ITM-1002' => [
                'external_id' => 'ITM-1002', 'name' => 'Loose Basmati Rice 1 kg', 'brand' => null,
                'category' => 'Grocery', 'category_2' => null, 'category_3' => 'Sale', 'category_4' => null,
                'is_active' => true, 'mrp' => null, 'tax_rate' => 5, 'hsn_code' => '1006',
                'price_incl_tax' => 110.00, 'price_excl_tax' => null, 'sku' => null, 'unit' => 'kg',
                'variants' => [], 'updated_at' => $at,
            ] + $stock(40),
            'ITM-2040' => [
                'external_id' => 'ITM-2040', 'name' => 'Cotton T-Shirt', 'brand' => 'Acme',
                'category' => 'Men', 'category_2' => 'T-Shirts', 'category_3' => null, 'category_4' => null,
                'is_active' => true, 'mrp' => 699.00, 'tax_rate' => 5, 'hsn_code' => '6109',
                'price_incl_tax' => 499.00, 'price_excl_tax' => 475.24, 'sku' => 'TEE', 'unit' => 'pcs',
                'variants' => [
                    ['options' => ['Colour' => 'Black', 'Size' => 'M'], 'sku' => 'TEE-BLK-M', 'price_incl_tax' => 499.00, 'is_active' => true] + $stock(8),
                    ['options' => ['Colour' => 'Black', 'Size' => 'L'], 'sku' => 'TEE-BLK-L', 'price_incl_tax' => 549.00, 'is_active' => true] + $stock(10),
                ],
                'updated_at' => $at, 'on_hand' => 0, 'stock_reason' => null, 'stock_note' => null, 'stock_updated_at' => $at,
            ],
        ],
        'customers' => [
            'PARTY-311' => ['external_id' => 'PARTY-311', 'name' => 'Priya Sharma', 'phone' => '9876543210', 'email' => 'priya@example.com', 'gstin' => null, 'city' => 'Pune', 'is_active' => true, 'updated_at' => $at],
            'PARTY-312' => ['external_id' => 'PARTY-312', 'name' => 'Rahul Verma', 'phone' => '9811122233', 'email' => null, 'gstin' => null, 'city' => 'Delhi', 'is_active' => true, 'updated_at' => $at],
        ],
        'orders' => [],
        'next' => ['product' => 4120, 'customer' => 500, 'sale' => 55000],
    ];
}

/**
 * The stock record a line or a count names: the item, or its variant by SKU for an item sold
 * in variants. Returned by reference, so callers change it in place.
 */
function &demo_stock_record(array &$data, ?string $itemId, ?string $sku): ?array
{
    $none = null;
    if ($itemId === null || ! isset($data['products'][$itemId])) {
        // Found by SKU alone: an item's own, or a variant's.
        foreach ($data['products'] as $id => $product) {
            if ($sku !== null && $product['sku'] === $sku && $product['variants'] === []) {
                return $data['products'][$id];
            }
            foreach ($product['variants'] as $i => $variant) {
                if ($sku !== null && $variant['sku'] === $sku) {
                    return $data['products'][$id]['variants'][$i];
                }
            }
        }

        return $none;
    }

    $product = &$data['products'][$itemId];
    if ($product['variants'] === []) {
        return $product;
    }
    foreach ($product['variants'] as $i => $variant) {
        if ($sku !== null && $variant['sku'] === $sku) {
            return $product['variants'][$i];
        }
    }

    return $none;
}

/** An item as POST /products takes it. Its stock goes in POST /stock, with the reason. */
function demo_product_item(array $p): array
{
    $variants = array_map(fn (array $v) => [
        'options' => $v['options'], 'sku' => $v['sku'], 'price_incl_tax' => $v['price_incl_tax'] ?? null,
        'price_excl_tax' => $v['price_excl_tax'] ?? null, 'hsn_code' => $v['hsn_code'] ?? null,
        'is_active' => $v['is_active'],
    ], $p['variants']);

    return array_intersect_key($p, array_flip([
        'external_id', 'name', 'brand', 'category', 'category_2', 'category_3', 'category_4', 'is_active',
        'mrp', 'tax_rate', 'hsn_code', 'price_incl_tax', 'price_excl_tax', 'sku', 'unit',
    ])) + ['variants' => $variants];
}

/**
 * An item's POST /stock rows not sent yet: its own, or one per variant for an item sold in
 * variants. With $markSent, they are marked sent.
 */
function demo_unsent_stock(array &$p, bool $markSent = false): array
{
    $rows = [];
    foreach ($p['variants'] === [] ? [null] : array_keys($p['variants']) as $i) {
        if ($i === null) {
            $record = &$p;
        } else {
            $record = &$p['variants'][$i];
        }
        if (! empty($record['stock_unsent'])) {
            $rows[] = [
                'item_external_id' => $p['external_id'],
                'sku' => $i === null ? $p['sku'] : $record['sku'],
                'on_hand' => $record['on_hand'], 'reason' => $record['stock_reason'], 'note' => $record['stock_note'],
            ];
            if ($markSent) {
                $record['stock_unsent'] = false;
            }
        }
        unset($record);
    }

    return $rows;
}

/**
 * Changes a stock record by $change, with why. A web order's own change ($reason null) is not
 * sent back: the store made it itself.
 */
function demo_move_stock(array &$record, int $change, ?string $reason, ?string $note = null): void
{
    $record['on_hand'] = max(0, (int) $record['on_hand'] + $change);
    $record['stock_reason'] = $reason;
    $record['stock_note'] = $note;
    $record['stock_updated_at'] = demo_now();
    if ($reason !== null) {
        $record['stock_unsent'] = true;
    }
}

// ---- Talking to the agent (docs/LOCAL-API.md) ---------------------------------------------------

/**
 * One call to the agent. No key: it only answers programs on this PC, and signs in to the
 * online store itself. $items is sent as {"items": [...]}; null makes it a GET.
 */
function demo_call(string $method, string $path, ?array $items = null): array
{
    $http = ['method' => $method, 'ignore_errors' => true, 'timeout' => 30];
    if ($items !== null) {
        $http['header'] = "Content-Type: application/json\r\n";
        $http['content'] = json_encode(['items' => array_values($items)], JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
    }
    $raw = @file_get_contents(demo_agent_url().'/'.$path, false, stream_context_create(['http' => $http]));
    if ($raw === false) {
        throw new RuntimeException('The agent did not answer at '.demo_agent_url().'. Is it installed and running?');
    }
    $status = (int) (explode(' ', $http_response_header[0] ?? '')[1] ?? 0);
    $body = json_decode($raw, true) ?? [];
    if ($status < 200 || $status >= 300) {
        throw new RuntimeException("{$method} /{$path}: ".($body['error'] ?? "HTTP {$status}"));
    }

    return $body;
}

/** POSTs a list in calls of at most 1000 items. */
function demo_post(string $path, array $items): void
{
    foreach (array_chunk($items, 1000) as $chunk) {
        demo_call('POST', $path, $chunk);
    }
}

/**
 * One sync with the agent, as the real software would run it every few minutes: takes what is
 * waiting for the shop (web orders, products made on the website, online sign-ups), saves it and
 * confirms it; then sends its own products, customers, stock changes and fulfilment. Returns one
 * line per thing it did.
 *
 * @throws RuntimeException when the agent can't be reached; nothing unsent is lost
 */
function demo_sync(): array
{
    $done = [];

    // 0. Is it the agent? If another program has its port, it may answer anything: send nothing.
    if ((demo_call('GET', 'health')['software'] ?? null) !== 'EcomVision Sync Agent') {
        throw new RuntimeException('Something other than the EcomVision agent answers at '.demo_agent_url().': another program has its port.');
    }

    // 1-3. Web orders (new ones, and ones that changed after the shop had them), products made
    // on the website and online sign-ups. Each is saved, then confirmed
    // with the shop's own id for it, so the store links them. A record still listed next time
    // (the agent had not synced yet) is found again and confirmed again, which is harmless.
    $lists = ['orders' => 'demo_save_order', 'online-products' => 'demo_save_online_product', 'online-customers' => 'demo_save_online_customer'];
    foreach ($lists as $list => $save) {
        $items = demo_call('GET', $list)['items'] ?? [];
        $saved = demo_transaction(function (array &$data) use ($items, $save) {
            $saved = [];
            foreach ($items as $item) {
                $saved[] = $save($data, $item);
            }

            return $saved;
        });
        foreach ($saved as [$line]) {
            $done[] = $line;
        }
        if ($saved !== []) {
            demo_post($list.'/received', array_column($saved, 1));
        }
    }

    // 4. What the shop has: the whole product and customer lists (the agent sends only what
    // changed), the stock changes not sent yet with their reasons, and fulfilment.
    $data = demo_transaction(fn (array &$data) => $data);
    demo_post('products', array_map('demo_product_item', array_values($data['products'])));
    demo_post('customers', array_map(fn ($c) => array_intersect_key($c, array_flip(['external_id', 'name', 'phone', 'email'])), array_values($data['customers'])));

    $stock = [];
    foreach ($data['products'] as $p) {
        array_push($stock, ...demo_unsent_stock($p));
    }
    $status = array_values(array_map(
        fn ($o) => ['number' => $o['number'], 'status' => $o['status'], 'carrier' => $o['carrier'], 'tracking_number' => $o['tracking_number']],
        array_filter($data['orders'], fn ($o) => ! empty($o['status_unsent'])),
    ));
    demo_post('stock', $stock);
    demo_post('order-status', $status);

    // Sent: marked so, unless it changed again meanwhile.
    demo_transaction(function (array &$now) use ($data) {
        foreach ($data['products'] as $id => $p) {
            if (isset($now['products'][$id]) && json_encode(demo_unsent_stock($p)) === json_encode(demo_unsent_stock($now['products'][$id]))) {
                demo_unsent_stock($now['products'][$id], markSent: true);
            }
        }
        foreach ($data['orders'] as $number => $o) {
            if (($now['orders'][$number]['status_updated_at'] ?? null) === $o['status_updated_at']) {
                $now['orders'][$number]['status_unsent'] = false;
            }
        }
    });

    $done[] = sprintf('Sent %d products, %d customers, %d stock changes and %d order updates.',
        count($data['products']), count($data['customers']), count($stock), count($status));

    return $done;
}

/**
 * Saves one web order from GET /orders, and returns [what happened, its confirmation]. A new
 * order is saved and its stock taken off together; one the shop already has (by number) is
 * updated: cancelled puts its stock back, once.
 */
function demo_save_order(array &$data, array $order): array
{
    $number = (string) $order['number'];

    if (! isset($data['orders'][$number])) {
        // The shopper: as linked, else by phone or email, else a new customer.
        $given = $order['customer'] ?? [];
        $customerId = isset($data['customers'][$given['external_id'] ?? '']) ? $given['external_id'] : null;
        foreach ($customerId ? [] : $data['customers'] as $id => $c) {
            if ((($given['phone'] ?? null) && $c['phone'] === $given['phone']) || (($given['email'] ?? null) && $c['email'] === $given['email'])) {
                $customerId = $id;
                break;
            }
        }
        if ($customerId === null) {
            $customerId = demo_next_id($data, 'customer', 'PARTY-');
            $data['customers'][$customerId] = ['external_id' => $customerId, 'name' => $given['name'] ?? 'Web customer',
                'phone' => $given['phone'] ?? null, 'email' => $given['email'] ?? null, 'gstin' => null,
                'city' => $order['shipping_address']['city'] ?? null, 'is_active' => true, 'updated_at' => demo_now()];
        }

        foreach ($order['lines'] ?? [] as $line) {
            $record = &demo_stock_record($data, $line['item_external_id'] ?? null, $line['sku'] ?? null);
            if ($record !== null) {
                demo_move_stock($record, -(int) $line['qty'], null);
            }
            unset($record);
        }
        $localId = demo_next_id($data, 'sale', 'SALE-');
        $data['orders'][$number] = [
            'local_id' => $localId, 'number' => $number, 'customer' => $customerId, 'status' => $order['status'] ?? 'confirmed',
            'lines' => $order['lines'] ?? [], 'total' => $order['total'] ?? null, 'invoice_number' => $order['invoice_number'] ?? null,
            'carrier' => null, 'tracking_number' => null, 'status_updated_at' => null, 'status_unsent' => false, 'restocked' => false,
            'received_at' => demo_now(),
        ];
        $happened = "Web order {$number} saved as {$localId}.";
    } else {
        $saved = &$data['orders'][$number];
        $happened = "Web order {$number} updated: {$order['status']}.";
        if (($order['status'] ?? null) === 'cancelled' && ! $saved['restocked']) {
            foreach ($saved['lines'] as $line) {
                $record = &demo_stock_record($data, $line['item_external_id'] ?? null, $line['sku'] ?? null);
                if ($record !== null) {
                    demo_move_stock($record, (int) $line['qty'], null);
                }
                unset($record);
            }
            $saved['restocked'] = true;
            $happened = "Web order {$number} cancelled; its stock is back.";
        }
        foreach (['status', 'invoice_number', 'payment_status'] as $field) {
            if (isset($order[$field])) {
                $saved[$field] = $order[$field];
            }
        }
        $localId = $saved['local_id'];
    }

    return [$happened, ['number' => $number, 'local_id' => $localId]];
}

/**
 * Saves a product made on the website, found by SKU when the shop has it already, and returns
 * [what happened, its confirmation].
 */
function demo_save_online_product(array &$data, array $item): array
{
    $found = ! empty($item['external_id']) && isset($data['products'][$item['external_id']]) ? $item['external_id'] : null;
    foreach ($found ? [] : $data['products'] as $id => $p) {
        if (! empty($item['sku']) && $p['sku'] === $item['sku']) {
            $found = $id;
        }
    }

    $variant = fn (array $v) => ['options' => $v['options'] ?? [], 'sku' => $v['sku'] ?? null,
        'price_incl_tax' => $v['price_incl_tax'] ?? null, 'price_excl_tax' => $v['price_excl_tax'] ?? null,
        'hsn_code' => $v['hsn_code'] ?? null, 'is_active' => $v['is_active'] ?? true,
        'on_hand' => 0, 'stock_reason' => null, 'stock_note' => null, 'stock_updated_at' => demo_now()];

    if ($found === null) {
        // A new item, with its categories and variants; stock starts at 0.
        $found = demo_next_id($data, 'product', 'ITM-');
        $data['products'][$found] = ['external_id' => $found, 'unit' => 'pcs', 'updated_at' => demo_now(),
            'on_hand' => 0, 'stock_reason' => null, 'stock_note' => null, 'stock_updated_at' => demo_now(),
            'variants' => array_map($variant, $item['variants'] ?? [])]
            + array_intersect_key($item, array_flip(['name', 'brand', 'category', 'category_2', 'category_3', 'category_4',
                'is_active', 'mrp', 'tax_rate', 'hsn_code', 'price_incl_tax', 'price_excl_tax', 'sku']));
        $happened = "Product {$item['name']} made online, added as {$found}.";
    } else {
        // One the shop has: new variants are added; its name, prices and stock stay.
        $product = &$data['products'][$found];
        $skus = array_column($product['variants'], 'sku');
        foreach ($item['variants'] ?? [] as $incoming) {
            if (! in_array($incoming['sku'] ?? null, $skus, true)) {
                $product['variants'][] = $variant($incoming);
            }
        }
        $happened = "Product {$item['name']} made online, linked to {$found}.";
    }

    return [$happened, ['online_id' => $item['online_id'], 'local_id' => $found]];
}

/** Saves a customer who signed up online, found by phone or email, and returns [what happened, its confirmation]. */
function demo_save_online_customer(array &$data, array $item): array
{
    $found = null;
    foreach ($data['customers'] as $id => $c) {
        if ((! empty($item['external_id']) && $id === $item['external_id'])
            || (! empty($item['phone']) && $c['phone'] === $item['phone'])
            || (! empty($item['email']) && $c['email'] === $item['email'])) {
            $found = $id;
            break;
        }
    }

    $id = $found ?? demo_next_id($data, 'customer', 'PARTY-');
    $data['customers'][$id] = [
        'external_id' => $id, 'name' => $item['name'] ?? ($data['customers'][$id]['name'] ?? 'Web customer'),
        'phone' => $item['phone'] ?? null, 'email' => $item['email'] ?? null,
        'gstin' => $data['customers'][$id]['gstin'] ?? null, 'city' => $data['customers'][$id]['city'] ?? null,
        'is_active' => $item['is_active'] ?? true, 'updated_at' => demo_now(),
    ];

    return [($found ? 'Customer linked: ' : 'Customer added: ')."{$data['customers'][$id]['name']} as {$id}.", ['online_id' => $item['online_id'], 'local_id' => $id]];
}
