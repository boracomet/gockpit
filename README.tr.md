<img src="internal/web/static/logo.svg" width="120" alt="">

# Gockpit

[English](README.md)

Kendi sunucunuz için Go ile yazılmış bir web hosting paneli. Web siteleri, veritabanları, e-posta, DNS, sertifikalar, yedekler, müşteriler ve bayiler: tarayıcıda, terminalde ve tek tek komutlarla. Sunucunun nasıl çalıştığını öğrenmek istemeyenler için yapıldı.

Rehberler: [docs/guide/tr](docs/guide/tr/install.md), daha rahat okumak için [gockpit.com/tr/docs](https://gockpit.com/tr/docs/).

**Henüz yayımlanmadı.** Neyin hazır, neyin eksik olduğu: [docs/features.md](docs/features.md) (İngilizce).

## Sunucuya kurun

Debian 12 ya da 13, ya da Ubuntu 22.04 ya da 24.04 kurulu boş bir sunucu ve en az 1 GB bellek gerekir. root olarak:

    curl -fsSLO https://github.com/boracomet/gockpit/releases/latest/download/install.sh
    sh install.sh

Betik programı indirir, imzasını denetler, panelinizin adresini ve parolasını gösterir. İlk sürüm çıkınca çalışır. O zamana kadar: `scripts/ci.sh` çalıştırın, `dist/gockpit-linux-amd64` dosyasını sunucuya kopyalayın ve orada `./gockpit-linux-amd64 setup` yazın.

    gockpit                    # terminal görünümü
    gockpit help               # bütün komutlar
    gockpit update             # en yeni sürüm; yanıt vermezse eskisi geri gelir
    gockpit uninstall          # paneli kaldırır, web siteleri kalır

## Nasıl kurulu

Tek dosyada iki program. **Panel** insanların gördüğü kısımdır; yetkisiz bir kullanıcıyla çalışır ve hiçbir komut çalıştırmaz. **Motor** root olarak çalışır, yalnızca belirli işlemleri bilir ve gelen her değeri kendisi denetler. Her müşteri ayrı bir Linux kullanıcısıdır, her sitenin kendi korumalı alanı ve sınırları vardır. Başka sunucular, iki tarafın da birbirinin anahtarını bildiği TLS ile bağlanır.

## Geliştirme

    go run ./cmd/preview                          # örnek verilerle sayfalar, http://localhost:8099
    scripts/ci.sh                                 # biçim, denetimler, testler, derleme
    scripts/lab/up.sh lab debian:12               # konteynerde gerçek, boş bir sunucu
    docker exec lab bash /root/lab/check.sh       # paneli oraya kurar ve kullanır
    scripts/ci.sh real debian:13 ubuntu:24.04     # aynısı birkaç sistemde, her şeyle
    scripts/release.sh 0.2.0 notes.json           # sürümü derler ve imzalar, hiçbir şey yayımlamaz

## Lisans

Gockpit, [Apache Lisansı 2.0](LICENSE) ile özgür yazılımdır. Başkalarından gelenler [NOTICE](NOTICE) dosyasında yazar.
