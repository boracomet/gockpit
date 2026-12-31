# HostBill

Tried with a real panel and a stand-in for HostBill, not with HostBill itself: that needs a licence, and its manual leaves a few things open. Make a test order before you sell.

First press "Connect a shop" on the page "Orders" of the panel. It shows the address, the port, an app password and a fingerprint. Leave the fingerprint out when the panel has a name of its own under "Settings"; then its certificate is enough.

1. Unpack the module in the folder of HostBill. It lands in `includes/modules/Hosting/gockpit`.
2. Under "Settings → Modules → Hosting", activate Gockpit.
3. Under "Settings → Apps", add a server: host name, app password, the port in the field "Port" and the fingerprint in its own field. "Test configuration" says whether it works.
4. In a product, choose the server, then the package and, if you like, a program.
5. For the click in the client area, switch on the widget "Open the panel" in the product. Your staff finds the same button in the details of the account.

A click on "Open the panel" signs the customer in, and your staff the same way. The link behind it works once and for two minutes. Whoever has a second step in the panel is still asked for it.

A customer with several orders gets several accounts. The first one signs in with their e-mail address, the others with that address and a short name behind a plus sign.
