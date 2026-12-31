package web

import "github.com/boracomet/gockpit/internal/core"

// fileWords are what static/files.js says. %s is filled in there.
var fileWords = map[string]core.Text{
	// Windows and folders
	"windows": core.T("Windows", "Pencereler"), "left_window": core.T("Left window", "Sol pencere"), "right_window": core.T("Right window", "Sağ pencere"),
	"two": core.T("Two windows", "İki pencere"), "two_hint": core.T("Two windows side by side", "Yan yana iki pencere"), "tools": core.T("Tools", "Araçlar"),
	"place": core.T("Website or account", "Site ya da hesap"), "all_files": core.T("All files", "Tüm dosyalar"), "all_of": core.T("%s: all files", "%s: tüm dosyalar"),
	"home": core.T("Home folder", "Ana klasör"), "folder": core.T("Folder", "Klasör"), "folders": core.T("Folders", "Klasörler"), "file": core.T("File", "Dosya"),
	"up": core.T("One folder up", "Üst klasör"), "reload": core.T("Read again", "Yenile"), "scan": core.T("Look for viruses", "Virüs ara"), "filter": core.T("Filter", "Süz"), "type_path": core.T("Type the path", "Yolu yaz"),
	"things": core.T("%s items", "%s öğe"), "of_all": core.T("of %s", "(toplam %s)"), "chosen": core.T("%s chosen", "%s seçili"), "cut_off": core.T("There are more. Use the search to find them.", "Daha fazlası var. Bulmak için aramayı kullanın."),
	"empty": core.T("This folder is empty", "Bu klasör boş"), "empty_hint": core.T("Drop files here, or press Upload.", "Dosyaları buraya bırakın ya da Yükle'ye basın."), "no_files": core.T("There are no files yet", "Henüz dosya yok"), "new_site": core.T("Make a website", "Web sitesi oluştur"),
	"choose": core.T("Choose %s", "%s öğesini seç"), "choose_all": core.T("Choose all", "Tümünü seç"),

	// Columns and kinds
	"name": core.T("Name", "Ad"), "size": core.T("Size", "Boyut"), "kind": core.T("Kind", "Tür"), "changed": core.T("Changed", "Değişme"), "rights": core.T("Rights", "İzinler"),
	"special": core.T("Special", "Özel"), "special_long": core.T("This is neither a file nor a folder. A program uses it.", "Bu ne dosya ne de klasör. Bir program kullanıyor."),
	"link": core.T("link", "bağlantı"), "link_to": core.T("Leads to", "Gösterdiği yer"), "link_lost": core.T("dead link", "kopuk bağlantı"), "link_lost_long": core.T("This link leads nowhere, or out of your files.", "Bu bağlantı hiçbir yere ya da dosyalarınızın dışına çıkıyor."),
	"alien": core.T("other owner", "başka sahip"), "alien_hint": core.T("Another user of the server owns this. “Repair the owner” makes it yours.", "Bu, sunucudaki başka bir kullanıcıya ait. “Sahibini onar” sizin yapar."), "owned_by": core.T("Owner", "Sahibi"),

	// What can be done
	"new": core.T("New", "Yeni"), "new_folder": core.T("New folder", "Yeni klasör"), "new_file": core.T("New file", "Yeni dosya"), "make": core.T("Make", "Oluştur"),
	"upload": core.T("Upload", "Yükle"), "upload_files": core.T("Files from this device", "Bu cihazdan dosyalar"), "upload_folder": core.T("A whole folder", "Bütün bir klasör"), "fetch": core.T("From an address on the internet", "İnternetteki bir adresten"),
	"open": core.T("Open", "Aç"), "edit": core.T("Edit", "Düzenle"), "download": core.T("Download", "İndir"), "more": core.T("More", "Diğer"), "more_of": core.T("More for %s", "%s için diğer işlemler"),
	"copy": core.T("Copy", "Kopyala"), "move": core.T("Move", "Taşı"), "copy_to": core.T("Copy to…", "Şuraya kopyala…"), "move_to": core.T("Move to…", "Şuraya taşı…"), "copy_over": core.T("Copy to the other window", "Diğer pencereye kopyala"), "move_over": core.T("Move to the other window", "Diğer pencereye taşı"),
	"copy_what": core.T("Copy %s", "%s kopyalansın"), "move_what": core.T("Move %s", "%s taşınsın"), "to_folder": core.T("To which folder?", "Hangi klasöre?"), "move_here": core.T("Move here", "Buraya taşı"), "copy_here": core.T("Copy here", "Buraya kopyala"),
	"cut": core.T("Cut", "Kes"), "paste": core.T("Paste", "Yapıştır"), "paste_n": core.T("Paste (%s)", "Yapıştır (%s)"), "double": core.T("Duplicate", "Çoğalt"),
	"held": core.T("%s copied. Go to a folder and paste.", "%s öğe kopyalandı. Bir klasöre gidip yapıştırın."), "held_cut": core.T("%s cut. Go to a folder and paste.", "%s öğe kesildi. Bir klasöre gidip yapıştırın."),
	"rename": core.T("Rename", "Yeniden adlandır"), "new_name": core.T("New name", "Yeni ad"), "no_slash": core.T("A name cannot have a “/” in it.", "Adın içinde “/” olamaz."), "save": core.T("Save", "Kaydet"), "cancel": core.T("Cancel", "Vazgeç"), "close": core.T("Close", "Kapat"),
	"remove": core.T("Delete", "Sil"), "erase": core.T("Delete for good", "Kalıcı sil"), "erase_ask": core.T("Delete %s for good? It does not go to the bin and cannot come back.", "%s kalıcı olarak silinsin mi? Çöp kutusuna gitmez ve geri gelmez."), "undo": core.T("Undo", "Geri al"), "bin": core.T("Bin", "Çöp kutusu"),
	"pack": core.T("Pack into an archive", "Arşiv yap"), "pack_now": core.T("Pack", "Paketle"), "archive": core.T("archive", "arsiv"), "archive_name": core.T("Name of the archive", "Arşivin adı"),
	"peek": core.T("Look inside", "İçine bak"), "peek_sum": core.T("%s files in %s folders, %s unpacked.", "%s dosya, %s klasör; açılınca %s."), "peek_more": core.T("Only the first ones are shown.", "Yalnızca ilkleri gösteriliyor."),
	"unpack": core.T("Unpack", "Arşivi aç"), "unpack_what": core.T("Unpack %s", "%s açılsın"), "unpack_text": core.T("If a name is there already, you are asked first.", "Aynı adda bir şey varsa önce size sorulur."), "unpack_here": core.T("Into this folder", "Bu klasöre"), "unpack_new": core.T("Into a new folder “%s”", "Yeni “%s” klasörüne"),
	"address": core.T("Address of the file", "Dosyanın adresi"), "fetch_hint": core.T("The server loads the file itself. The address begins with https://", "Dosyayı sunucunun kendisi indirir. Adres https:// ile başlar."), "name_free": core.T("Name, if it should be another one", "Farklı olsun isterseniz adı"), "download_now": core.T("Load", "İndir"),
	"count": core.T("Size of the folder", "Klasörün boyutu"), "count_now": core.T("Count", "Hesapla"), "counted": core.T("%s in %s files", "%s, %s dosya"),
	"own": core.T("Repair the owner", "Sahibini onar"), "own_ask": core.T("Make everything in %s belong to this account again?", "%s içindeki her şey yeniden bu hesaba ait olsun mu?"),
	"info": core.T("Properties", "Özellikler"),

	// Rights
	"rights_of": core.T("Rights of %s", "%s izinleri"), "owner": core.T("Website and you", "Site ve siz"), "owner_hint": core.T("Your programs, FTP and this page", "Programlarınız, FTP ve bu sayfa"), "group": core.T("Web server", "Web sunucusu"), "group_hint": core.T("Shows files to visitors", "Dosyaları ziyaretçilere gösterir"), "others": core.T("Everybody else", "Diğer herkes"), "others_hint": core.T("Other programs on the server", "Sunucudaki diğer programlar"),
	"may_read": core.T("read", "okur"), "may_write": core.T("change", "değiştirir"), "may_run": core.T("run or open", "çalıştırır ya da açar"), "nothing": core.T("nothing", "hiçbir şey"),
	"usual": core.T("Usual", "Olağan"), "only_me": core.T("Only me", "Yalnız ben"), "program": core.T("Program", "Program"), "as_number": core.T("As a number", "Sayı olarak"), "rights_open": core.T("Everybody could change this. Programs that ask for it nearly always work without.", "Bunu herkes değiştirebilir. Bunu isteyen programlar neredeyse her zaman bu olmadan da çalışır."),
	"deep": core.T("Also everything inside", "İçindeki her şey de"), "deep_hint": core.T("Folders stay open for those who may read them, and files do not become programs.", "Klasörler, okuyabilenler için açık kalır; dosyalar programa dönüşmez."), "deep_for": core.T("For what?", "Neler için?"), "deep_all": core.T("Files and folders", "Dosyalar ve klasörler"), "deep_files": core.T("Only files", "Yalnız dosyalar"), "deep_folders": core.T("Only folders", "Yalnız klasörler"),

	// Questions and work
	"taken_one": core.T("%s is already there.", "%s zaten var."), "taken_some": core.T("%s files are already there.", "%s dosya zaten var."), "taken_many": core.T("Your answer counts for every name that is taken.", "Yanıtınız, var olan her ad için geçerlidir."), "replace": core.T("Replace", "Değiştir"), "both": core.T("Keep both", "İkisini de tut"), "skip": core.T("Skip", "Atla"),
	"working": core.T("Working", "Sürüyor"), "stop": core.T("Stop", "Durdur"), "pause": core.T("Pause", "Duraklat"), "go_on": core.T("Go on", "Devam et"), "paused": core.T("Paused", "Duraklatıldı"), "waiting": core.T("No connection. It goes on by itself.", "Bağlantı yok. Kendiliğinden devam edecek."),
	"uploading": core.T("Uploading %s", "%s yükleniyor"), "uploaded": core.T("Uploaded.", "Yüklendi."), "of": core.T("%s of %s", "%s / %s"), "n_of": core.T("file %s of %s", "dosya %s / %s"), "left": core.T("%s left", "%s kaldı"), "seconds": core.T("%s s", "%s sn"), "minutes": core.T("%s min", "%s dk"),

	// Looking
	"view": core.T("View", "Görünüm"), "as_list": core.T("List", "Liste"), "as_tiles": core.T("Tiles with pictures", "Resimli kutular"), "sort_by": core.T("Sort by: %s", "Sırala: %s"), "show_tree": core.T("Folder tree", "Klasör ağacı"), "show_hidden": core.T("Hidden files", "Gizli dosyalar"), "keys": core.T("Keys", "Kısayollar"),
	"search": core.T("Search", "Ara"), "search_hint": core.T("Search by name or content", "Ada ya da içeriğe göre ara"), "back": core.T("Back", "Önceki"), "next": core.T("Next", "Sonraki"), "no_picture": core.T("The browser cannot show this file.", "Tarayıcı bu dosyayı gösteremiyor."),
	"k_open": core.T("Open", "Aç"), "k_rename": core.T("Rename", "Yeniden adlandır"), "k_remove": core.T("Into the bin", "Çöp kutusuna"), "k_erase": core.T("Delete for good", "Kalıcı sil"), "k_copy": core.T("Copy", "Kopyala"), "k_cut": core.T("Cut", "Kes"), "k_paste": core.T("Paste", "Yapıştır"), "k_double": core.T("Duplicate", "Çoğalt"),
	"k_all": core.T("Choose all", "Tümünü seç"), "k_pick": core.T("Choose or not", "Seç ya da bırak"), "k_range": core.T("Choose several in a row", "Art arda birkaçını seç"), "k_up": core.T("One folder up", "Üst klasör"), "k_filter": core.T("Filter", "Süz"), "k_other": core.T("To the other window", "Diğer pencereye geç"), "k_info": core.T("Properties", "Özellikler"), "k_menu": core.T("Menu", "Menü"),
}

// editWords are what static/edit.js says.
var editWords = map[string]core.Text{
	"save": core.T("Save", "Kaydet"), "saved": core.T("Saved.", "Kaydedildi."), "undo": core.T("Undo", "Geri al"), "redo": core.T("Redo", "Yinele"), "find": core.T("Find and replace", "Bul ve değiştir"), "line": core.T("Go to line", "Satıra git"), "wrap": core.T("Break long lines", "Uzun satırları kır"),
	"files": core.T("Files", "Dosyalar"), "open_files": core.T("Open files", "Açık dosyalar"), "close_file": core.T("Close %s", "%s dosyasını kapat"), "cancel": core.T("Cancel", "Vazgeç"), "settings": core.T("Settings", "Ayarlar"), "home": core.T("Home folder", "Ana klasör"), "up": core.T("One folder up", "Üst klasör"),
	"unsaved": core.T("%s is not saved", "%s kaydedilmedi"), "unsaved_text": core.T("What you wrote is lost when you close it.", "Kapatırsanız yazdıklarınız kaybolur."), "lose": core.T("Close without saving", "Kaydetmeden kapat"), "not_saved": core.T("not saved", "kaydedilmedi"),
	"changed": core.T("%s was changed meanwhile", "%s bu arada değişti"), "changed_text": core.T("Somebody or a program saved this file after you opened it.", "Siz açtıktan sonra biri ya da bir program bu dosyayı kaydetti."), "mine": core.T("Save mine", "Benimkini kaydet"), "theirs": core.T("Load the new one", "Yenisini aç"),
	"mistake": core.T("There is a mistake", "Bir hata var"), "to_mistake": core.T("Go to the line", "Satıra git"), "anyway": core.T("Save anyway", "Yine de kaydet"),
	"check": core.T("Look for mistakes before saving", "Kaydetmeden önce hataları ara"), "check_hint": core.T("For PHP and JSON", "PHP ve JSON için"), "charset": core.T("Character set", "Karakter seti"), "charset_ask": core.T("What should happen with %s?", "%s ile ne yapılsın?"), "read_as": core.T("Read the file with it", "Dosyayı onunla oku"), "save_as": core.T("Save the file with it", "Dosyayı onunla kaydet"),
	"lines": core.T("End of a line", "Satır sonu"), "lines_unix": core.T("Linux (LF)", "Linux (LF)"), "lines_dos": core.T("Windows (CRLF)", "Windows (CRLF)"), "at": core.T("Line %s, column %s", "Satır %s, sütun %s"), "which_line": core.T("Number of the line", "Satırın numarası"), "go": core.T("Go", "Git"),
}

// cmWords are the words of the editor itself. The keys are its own English ones.
var cmWords = map[string]string{
	"Find": "Bul", "Replace": "Yerine", "next": "sonraki", "previous": "önceki", "all": "tümünü seç", "match case": "büyük/küçük harf", "by word": "tam sözcük", "regexp": "düzenli ifade", "replace": "değiştir", "replace all": "tümünü değiştir", "close": "kapat",
	"current match": "şimdiki", "replaced $ matches": "$ yerde değiştirildi", "replaced match on line $": "$. satırda değiştirildi", "on line": "satır", "Go to line": "Satıra git", "go": "git",
	"Folded lines": "Katlanmış satırlar", "Unfolded lines": "Açılmış satırlar", "to": "–", "folded code": "katlanmış kod", "unfold": "aç", "Fold line": "Satırı katla", "Unfold line": "Satırı aç", "Control character": "Kontrol karakteri", "Selection deleted": "Seçim silindi",
}
