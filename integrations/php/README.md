# PHP

`Gockpit.php` is the whole library. It needs PHP 7.4 with cURL or newer and nothing else. Copy it into your shop; an example stands at its top.

Press "Connect a shop" on the page "Orders" of the panel. It shows the address, the port, an app password and a fingerprint. The fingerprint is only needed as long as the panel has no name of its own under "Settings". Keep the app password out of your code, in the environment or in a settings file nobody can read from outside.

- `make` with the number of your order makes the account and, with a domain, the website. The same number again makes nothing twice.
- `show` or `wait` says how it stands; the answer holds a finished letter for the customer.
- `link` opens the account of the customer once. Make it when somebody clicks.
- `change`, `more`, `pause`, `resume` and `remove` do the rest.
- `genuine` checks that a message at an address of yours really comes from the panel.
