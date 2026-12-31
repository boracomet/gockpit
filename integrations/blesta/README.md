# Blesta

Tried with a real panel and a stand-in for Blesta, not with Blesta itself: that needs a licence, a trial of 30 days is free. Make a test order before you sell.

First press "Connect a shop" on the page "Orders" of the panel. It shows the address, the port, an app password and a fingerprint. Leave the fingerprint out when the panel has a name of its own under "Settings"; then its certificate is enough.

1. Unpack the module in the folder of Blesta. It lands in `components/modules/gockpit`.
2. Under "Settings → Company → Modules → Available", install Gockpit, press "Manage" and add the panel.
3. In a package, choose the module, then the package of the panel and, if you like, a program.
4. For the letter to the customer there are the tags `{service.gockpit_login}`, `{service.gockpit_password}` and `{service.gockpit_domain}`.

The button stands in the tab "Open the panel" of the service.

A click on "Open the panel" signs the customer in, and your staff the same way. The link behind it works once and for two minutes. Whoever has a second step in the panel is still asked for it.

A customer with several orders gets several accounts. The first one signs in with their e-mail address, the others with that address and a short name behind a plus sign.
