package store

// Orders of a shop. The number belongs to whoever sells: all administrators together (owner is empty), or one reseller.
const orderTables = `
ALTER TABLE tokens ADD COLUMN scope TEXT NOT NULL DEFAULT '';
CREATE TABLE orders (id INTEGER PRIMARY KEY, owner INTEGER REFERENCES users(id) ON DELETE CASCADE, number TEXT NOT NULL, shop TEXT NOT NULL DEFAULT '',
	user INTEGER REFERENCES users(id) ON DELETE SET NULL, site INTEGER NOT NULL DEFAULT 0, task INTEGER NOT NULL DEFAULT 0, app TEXT NOT NULL DEFAULT '', paper TEXT NOT NULL DEFAULT '', created INTEGER NOT NULL);
CREATE UNIQUE INDEX orders_number ON orders (coalesce(owner, 0), number);
CREATE UNIQUE INDEX orders_user ON orders (user);
`
