---
title: Komut satırı ve terminal görünümü
short: Komut satırı
description: Panelin yaptığı her şey komut olarak, betikler için JSON olarak ve terminalde bir görünüm olarak da çalışır.
---
Sunucuya root olarak SSH ile girin.

## Terminal görünümü

```
gockpit
```

Siteleri, dosyaları, veritabanlarını ve diğer her şeyi tarayıcı olmadan, klavyeyle gösterir.

## Tek tek komutlar

```
gockpit status
gockpit sites
gockpit sites add example.com --php 8.4 --app wordpress
gockpit ssl example.com
gockpit logs example.com
gockpit backup example.com
gockpit help
```

`gockpit help` bütün komutları listeler. Komutun sonuna `--help` ekleyince seçeneklerini görürsünüz:

```
gockpit sites add --help
```

## Betikler için

`--json` çıktıyı JSON olarak verir. `--as` başka birinin adına, onun haklarıyla çalışır:

```
gockpit sites --json
gockpit sites add example.com --static --as anna@example.com
```

Panelin her sayfasının JSON yanıtı da vardır:

```
gockpit api GET /sites
```

## Başka bir bilgisayardan

Başka yerdeki programlar bir uygulama parolası ve `/api` adresini kullanır. Parolayı **Yapay zekâ** altında, mağaza için **Siparişler** altında oluşturun. Her çağrı JSON ile bir istektir; [Satış](selling.md#kitaplik-olmadan) sayfasına bakın.

## Sık gerekenler

| Komut | Ne yapar |
|---|---|
| `gockpit doctor --repair` | sorunları bulur, güvenli olanları onarır |
| `gockpit password E-POSTA` | panel için yeni parola |
| `gockpit vpn off` | dışarıda kaldığınızda paneli yeniden açar |
| `gockpit run ALAN-ADI KOMUT` | bir sitenin içinde komut çalıştırır |
| `gockpit tasks` | arka planda çalışanlar |
| `gockpit update` | panelin en yeni sürümü |
