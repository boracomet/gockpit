# Clientexec

Tried with a real panel and a stand-in for Clientexec, not with Clientexec itself: that needs a licence, a trial of 30 days is free. Make a test order before you sell.

First press "Connect a shop" on the page "Orders" of the panel. It shows the address, the port, an app password and a fingerprint. Leave the fingerprint out when the panel has a name of its own under "Settings"; then its certificate is enough.

For Clientexec 6.8 and 7.

1. Unpack the module in the folder of Clientexec. It lands in `plugins/server/gockpit`.
2. Under "Settings → Products → Servers", add one with the plugin Gockpit: address, app password, port, fingerprint. Test the connection.
3. In a product, choose the server, write the name of the package as it stands in the panel, and choose whether a website or a program comes with it.

A click on "Open the panel" signs the customer in, and your staff the same way. The link behind it works once and for two minutes. Whoever has a second step in the panel is still asked for it.

A customer with several orders gets several accounts. The first one signs in with their e-mail address, the others with that address and a short name behind a plus sign.
