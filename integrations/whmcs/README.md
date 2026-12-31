# WHMCS

Makes an account in the panel when an order is paid, pauses it when an invoice is not, and changes or deletes it. Tried with a real panel and a stand-in for WHMCS, not with WHMCS itself: that needs a licence.

1. Copy the folder `modules/servers/gockpit` into the folder of WHMCS, to `modules/servers/gockpit`.
2. In the panel, open "Account" and make an app password that may change things. Use an account of the kind that owns the customers: an administrator, or a reseller for their own shop.
3. In WHMCS, under "Servers", add one: type "Gockpit", the host name of the panel, port 8443, "Secure" ticked, the app password in the field "Password". The user name stays empty. "Test Connection" says whether it works.
4. In a product, under "Module Settings", choose that server and write the name of the package as it stands in the panel.

The panel needs a certificate programs accept: give the server a name under "Settings" there. Without one, put the fingerprint of its key into the field "Access Hash". It is printed by this command on the server:

    openssl s_client -connect 127.0.0.1:8443 </dev/null 2>/dev/null | openssl x509 -pubkey -noout | openssl pkey -pubin -outform der | openssl dgst -sha256 -binary | base64 | sed 's/^/sha256\/\//'

Clients who are signed in to WHMCS open their panel with one click there. The link behind it works once and for two minutes. Whoever has a second step in the panel is still asked for it.

A client with several orders gets several accounts. The first one signs in with the address of the client, the others with that address and the user name of the service behind a plus sign.
