package engine

import (
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestMongoAsk(t *testing.T) {
	for in, want := range map[string]string{
		`{"count": "people"}`:          `{"count":"people"}`,
		`{find: 'people', filter: {}}`: `{"find":"people","filter":{}}`,
		`db.people.find()`:             `{"find":"people","filter":{}}`,
		`db.people.find({age: {$gt: 30}}).sort({name: 1}).limit(5);`:                    `{"find":"people","filter":{"age":{"$gt":30}},"sort":{"name":1},"limit":5}`,
		`db.getCollection("my-people").findOne({a: true, b: null, true: 1}, {name: 1})`: `{"find":"my-people","filter":{"a":true,"b":null,"true":1},"projection":{"name":1},"limit":1}`,
		`db.shop.orders.countDocuments({x: 'a"b)}'})`:                                   `{"count":"shop.orders","query":{"x":"a\"b)}"}}`,
		`db.p.insertOne({n: 'O\'Neil', at: ISODate("2026-12-31T00:00:00Z"), x: 1.5e3})`: `{"insert":"p","documents":[{"n":"O'Neil","at":{"$date":"2026-12-31T00:00:00Z"},"x":1500.0}]}`,
		`db.p.insertMany([{a: 1}, {a: -2}])`:                                            `{"insert":"p","documents":[{"a":1},{"a":-2}]}`,
		`db.p.updateMany({a: 1}, {$set: {b: 2}}, {upsert: true})`:                       `{"update":"p","updates":[{"q":{"a":1},"u":{"$set":{"b":2}},"multi":true,"upsert":true}]}`,
		`db.p.deleteOne({_id: ObjectId("65a1b2c3d4e5f60718293a4b")})`:                   `{"delete":"p","deletes":[{"q":{"_id":{"$oid":"65a1b2c3d4e5f60718293a4b"}},"limit":1}]}`,
		`db.p.aggregate([{$group: {_id: "$city", n: {$sum: 1}}}])`:                      `{"aggregate":"p","pipeline":[{"$group":{"_id":"$city","n":{"$sum":1}}}],"cursor":{}}`,
		`db.p.createIndex({name: 1}, {unique: true})`:                                   `{"createIndexes":"p","indexes":[{"key":{"name":1},"name":"name","unique":true}]}`,
	} {
		d, err := mongoAsk(in)
		if err != nil {
			t.Errorf("%s: %v", in, err)
			continue
		}
		if b, err := bson.MarshalExtJSON(d, false, false); err != nil || string(b) != want {
			t.Errorf("%s became %s (%v), want %s", in, b, err, want)
		}
	}
	if d, err := mongoAsk(" show collections; "); d != nil || err != nil {
		t.Errorf("show collections became %v, %v", d, err)
	}
	for _, in := range []string{"", "select 1", "db.p", "db.p.find(", "db.p.deleteMany()", "db.p.updateOne({})", "db.p.find({$where: function() { return true }})", "db.p.find().forEach(printjson)", "db.p.drop(); db.q.drop()", "{}", `db.p.find({a: b})`, "use admin"} {
		if d, err := mongoAsk(in); err == nil {
			t.Errorf("%q was taken as %v", in, d)
		}
	}
}

func TestMongoRows(t *testing.T) {
	r := Result{}
	r.add(bson.D{{Key: "a", Value: 1}, {Key: "b", Value: "x"}})
	r.add(bson.D{{Key: "b", Value: nil}, {Key: "c", Value: bson.D{{Key: "d", Value: bson.A{1, "y"}}}}})
	if len(r.Columns) != 3 || len(r.Rows[0]) != 3 || r.Rows[0][2] != nil || r.Rows[1][0] != nil || r.Rows[1][1] != nil || *r.Rows[1][2] != `{"d":[1,"y"]}` {
		t.Errorf("%v %v", r.Columns, r.Rows)
	}
}

func TestMongoTarget(t *testing.T) {
	for _, x := range []struct {
		id, version, arch, want string
		foreign                 bool
	}{{"debian", "12", "x86_64", "debian12", false}, {"debian", "13", "aarch64", "ubuntu2404", true}, {"debian", "12", "aarch64", "ubuntu2204", true}, {"ubuntu", "24.04", "aarch64", "ubuntu2404", false}} {
		if got, f := mongoTarget(x.id, x.version, x.arch); got != x.want || f != x.foreign {
			t.Errorf("%v: %s %v", x, got, f)
		}
	}
}
