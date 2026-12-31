# WHMCS

Tried with a real panel and a stand-in for WHMCS, not with WHMCS itself: that needs a licence. Make a test order before you sell.

First press "Connect a shop" on the page "Orders" of the panel. It shows the address, the port, an app password and a fingerprint. Leave the fingerprint out when the panel has a name of its own under "Settings"; then its certificate is enough.

1. Unpack the module in the folder of WHMCS. It lands in `modules/servers/gockpit`.
2. Under "Servers", add one: type "Gockpit", the address of the panel, its port, "Secure" ticked, the app password in the field "Password", the fingerprint in "Access Hash". The user name stays empty. "Test Connection" says whether it works.
3. In a product, under "Module Settings", choose that server, then the package and, if you like, a program that is installed.

"Run Module Command → Create" may be pressed again when something failed.

## From the older module

The module used to find accounts by their short name. Now it uses the number of the order, `whmcs-` and the number of the service. Tell the panel once for every service you have: `gockpit orders adopt whmcs-123 EMAIL` on the server.

A click on "Open the panel" signs the customer in, and your staff the same way. The link behind it works once and for two minutes. Whoever has a second step in the panel is still asked for it.

A customer with several orders gets several accounts. The first one signs in with their e-mail address, the others with that address and a short name behind a plus sign.
