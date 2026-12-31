# FOSSBilling

Tried with a real panel and the classes of FOSSBilling 0.8.9, but not by clicking through its pages. Make a test order before you sell.

First press "Connect a shop" on the page "Orders" of the panel. It shows the address, the port, an app password and a fingerprint. Leave the fingerprint out when the panel has a name of its own under "Settings"; then its certificate is enough.

For FOSSBilling 0.8 or newer.

1. Unpack the module in the folder of FOSSBilling. It lands in `library/Server/Manager`.
2. Under "System → Hosting plans and servers → New server", choose Gockpit: address, port, the app password in its field and the fingerprint in its own field. Test the connection.
3. Make a hosting plan whose name is that of the package in the panel. Under it you can add values: `website` = `1` makes a website for the domain, `app` = `wordpress` installs a program, `locale` = `tr` is the language.

FOSSBilling does not tell modules the number of an order, so the user name of the service takes its place. Leave it as it is after the order was set up. The staff finds no button there; open the account from the page "Orders" of the panel.

A click on "Open the panel" signs the customer in, and your staff the same way. The link behind it works once and for two minutes. Whoever has a second step in the panel is still asked for it.

A customer with several orders gets several accounts. The first one signs in with their e-mail address, the others with that address and a short name behind a plus sign.
