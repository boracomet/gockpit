# Selling hosting

A shop takes the order and the money, the panel does the rest: it makes the account, the website and, when wanted, a program such as WordPress. The customer gets a letter with everything they need and opens the panel from the shop with one click.

| Folder | For |
| --- | --- |
| `whmcs`, `hostbill`, `blesta`, `wisecp`, `fossbilling`, `clientexec` | a module for this billing program, with a guide in its folder |
| `php`, `node`, `python`, `golang` | a small library for a shop you write yourself, one file each |
| `test` | an order from beginning to end with each of them, against a real panel |

The page "Orders" of the panel hands them out as zip files.

## Connect a shop

Open "Orders" in the panel and press "Connect a shop". You get the address, the port, an app password and the fingerprint of the panel's key. The app password opens orders and nothing else. Administrators and resellers can do this; a reseller's shop only reaches the reseller's own orders.

A panel with a name of its own (page "Settings") has a certificate every program accepts. Then the fingerprint stays empty. Until then, enter it: the shop then talks to this one panel and to nobody else.

## What was tried

Every module was run against a real panel with stand-ins for the billing program around it, the one for FOSSBilling also with the classes of the real 0.8.9. WHMCS, HostBill, Blesta, WISECP and Clientexec themselves need a licence and were **not** tried: make one test order before you sell. HostBill documents the least of them, so look there most closely.

One click opens the account of a customer, for the customer and for your staff. There is no click that opens the panel as its administrator: an app password must not become a whole administrator.

## A shop of your own

Every tool is `POST https://PANEL:8443/api/NAME` with JSON and the header `Authorization: Bearer gp_…`. `GET /api` describes all of them as OpenAPI 3.1. The libraries do just this.

| Tool | Does |
| --- | --- |
| `order_choices` | packages, programs, servers and languages to choose from |
| `make_order` | makes the account and, with `domain` or `app`, the website |
| `show_order`, `list_orders` | how it stands, what it uses, what the customer has to know |
| `change_order` | package, password, e-mail, name |
| `give_order_more` | extras on top of the package |
| `pause_order`, `remove_order` | the invoice was not paid, the contract ended |
| `order_link` | an address that signs in once, within two minutes |

Good to know:

- You choose the number of the order. It has letters, digits and `. _ : -`, at least one digit, and at most 64 signs. The same number again gives the same account and makes nothing twice, so repeat it without fear when the line breaks. What failed is tried again.
- `make_order` answers at once; a website takes a little longer. `state` goes from `working` to `ready` or `failed`. Ask `show_order`, or add an address of your shop under "Notifications": it gets a message when the order is ready.
- `letter` is a finished letter in the language of the customer. Passwords stay in the answer for one day.
- A person with a second order gets an account of its own that signs in as `name+short@domain`.
- Make a link when somebody clicks and lead them there at once. Do not send it by e-mail.
- `error.text` says in plain words what is wrong, `error.field` names the value.

Messages carry the header `X-Gockpit-Signature: t=TIME,v1=SIGN`. SIGN is the HMAC-SHA256 of the time, a dot and the body, with the secret the page "Notifications" showed. Each library has a function that checks it (`genuine`).
