package core

// DBKind is a kind of database customers can have.
type DBKind struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	Note  Text   `json:"note"`
	Host  string `json:"host"`
	Port  int    `json:"port"`
}

var DBKinds = []DBKind{
	{"mariadb", "MariaDB", T("for almost every program", "neredeyse her program için"), "localhost", 3306},
	// "localhost" would lead PHP to the socket of MariaDB.
	{"mysql", "MySQL", T("for programs that ask for the original", "özgün sürümü isteyen programlar için"), "127.0.0.1", 3307},
	{"postgresql", "PostgreSQL", T("often used with Node.js and Python", "Node.js ve Python ile sık kullanılır"), "127.0.0.1", 5432},
	{"mongodb", "MongoDB", T("documents instead of tables", "tablo yerine belgeler"), "127.0.0.1", 27017},
}

// DBKindOf finds a kind, an empty one when there is none of this name.
func DBKindOf(name string) DBKind {
	for _, k := range DBKinds {
		if k.Name == name {
			return k
		}
	}
	return DBKind{}
}
