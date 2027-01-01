---
title: Veritabanları
short: Veritabanları
description: MariaDB, MySQL, PostgreSQL ve MongoDB yan yana. phpMyAdmin ve Adminer ikinci parola istemeden açılır.
---
## Oluşturun

**Veritabanları**'nı açıp **Yeni veritabanı**'na basın. Hangi site için olduğunu söyleyin; böylece sitenin yedekleri onu da içerir. Panel sunucuyu, adı, kullanıcıyı ve parolayı gösterir. Programınız bu dördünü ister.

Alışılmış seçim MariaDB'dir. MySQL, PostgreSQL ve MongoDB onun yanında çalışabilir. Yöneticiler bunları **Programlar** altında kurar.

WordPress ve diğer hazır programlar veritabanlarını kendileri oluşturur.

## İçine bakın

**Aç**, phpMyAdmin ya da Adminer'e götürür; ayrı parola istemez. Yalnızca bu veritabanını görürsünüz. Panelin kendisi de tabloları gösterir ve komut çalıştırır.

## Veri getirin, veri alın

```
gockpit databases import shop shop.sql
gockpit databases export shop shop.sql
```

İkisi de veritabanının sayfasından da yapılır.

## Başka kullanıcılar

Bir veritabanının, her biri ayrı parolalı birkaç kullanıcısı olabilir. Kimi her şeyi değiştirir, kimi yalnızca okur:

```
gockpit databases users add shop report --read
```

## Dışarıdan

Veritabanları internete yanıt vermez. Bilgisayarınızdan ulaşmak için SSH tüneli kullanın. DBeaver ve TablePlus gibi programlar bunu yapabilir. Sunucu ve kullanıcı **Dosya erişimi** altında yazar.

## Redis ile daha hızlı siteler

**Siteleriniz için hızlı bellek** altında Redis ya da Memcached'i açarsınız. Ona yalnızca sizin siteleriniz ulaşır. WordPress onu zaten bilir: orada Redis Object Cache eklentisini kurun.
