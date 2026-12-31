# WISECP

Tried with a real panel and a stand-in for WISECP, not with WISECP itself: that needs a licence. Make a test order before you sell.

First press "Connect a shop" on the page "Orders" of the panel. It shows the address, the port, an app password and a fingerprint. Leave the fingerprint out when the panel has a name of its own under "Settings"; then its certificate is enough.

For WISECP 5.

1. Unpack the module in the folder of WISECP. It lands in `coremio/modules/Servers/Gockpit`.
2. Add a server of the type "Gockpit": address, port, SSL on, the app password in the field "Access Hash", the fingerprint in its own field. Test the connection.
3. In a hosting product, choose the server, then the package and, if you like, a program.

A click on "Open the panel" signs the customer in, and your staff the same way. The link behind it works once and for two minutes. Whoever has a second step in the panel is still asked for it.

A customer with several orders gets several accounts. The first one signs in with their e-mail address, the others with that address and a short name behind a plus sign.
