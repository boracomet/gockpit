---
title: Sell hosting: WHMCS, HostBill, API and SDK
short: Selling
description: Connect WHMCS, HostBill, Blesta, WISECP, FOSSBilling, Clientexec or your own shop. An order sets up the account by itself.
---
Your shop takes the order and the money. The panel makes the account, the website and, when wanted, a program such as WordPress. The customer opens the panel from your shop with one click.

## Connect a shop

1. Open **Orders** and press **Connect a shop**. You get the address of the panel, a port and an app password. It opens orders and nothing else.
2. Under **Modules and libraries** fetch the module for your shop. Unpack it there. The guide lies inside.
3. Enter the three values in the shop and press its test button.
4. Link each product of your shop to a package of the panel.

There are modules for WHMCS, HostBill, Blesta, WISECP, FOSSBilling and Clientexec.

> Each module was tried against a real panel, but the billing programs themselves were replaced by stand-ins, because they need a licence. Make one test order before you sell.

## What happens to an order

| In the shop | In the panel |
|---|---|
| paid | account, website and program are made |
| invoice overdue | the account is paused |
| paid after all | it is switched on again |
| other package | the limits change |
| cancelled | the account is deleted, its backups stay |

## A shop of your own

There are libraries for PHP, Node.js, Python and Go, one file each and without other packages:

```
const shop = new Shop({ host, password })

await shop.make({
  order:   'A-1042',
  email:   'ada@example.com',
  package: 'Starter',
  domain:  'shop.example',
  app:     'wordpress',
})

res.redirect(await shop.link('A-1042'))
```

The same order number never makes anything twice. Repeat the call without fear when the line breaks.

## Without a library

Every step is a request with JSON:

```
curl https://panel.example.com:8443/api/show_order \
  -H "Authorization: Bearer gp_…" \
  -H "Content-Type: application/json" \
  -d '{"order": "A-1042"}'
```

| Name | Does |
|---|---|
| `order_choices` | packages, programs and servers to choose from |
| `make_order` | makes the account, the website and the program |
| `show_order`, `list_orders` | how it stands and what it uses |
| `change_order` | package, password, e-mail, name |
| `give_order_more` | extras on top of the package |
| `pause_order`, `remove_order` | pause, switch on again, delete |
| `order_link` | an address that signs in once, within two minutes |

`GET /api` with the app password describes all fields as OpenAPI.
