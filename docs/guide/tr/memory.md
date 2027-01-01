---
title: Ne kadar bellek kullanır
short: Bellek karşılaştırması
description: Gockpit boştayken bütün sunucu 256 MB kullanır, Linux dahil. Nasıl ölçüldüğü ve diğer panellerin rakamlarının ne anlattığı.
---
Bu sayfadaki bütün rakamlar **Linux dahil bütün sunucu** içindir; sunucu boşta ve üzerinde hiç site yok.

| | Kullanılan bellek | Ölçen |
|---|---:|---|
| Boş Debian 13 | 205 MB | biz |
| **Gockpit** | **256 MB** | biz |
| Virtualmin | 705 MB | DreamHost |
| CloudPanel | 960 MB | DreamHost |
| HestiaCP | 1.685 MB | DreamHost |

Bizim 256 MB'ın 45 MB'ı Gockpit'in kendisi. Kalanı Linux ve nginx.

## Nasıl ölçüldü

Biz ve [DreamHost](https://www.dreamhost.com/guides/lamp/leaving-cpanel-control-panels-on-a-vps/) aynı yöntemi, her birimiz kendi makinemizde kullandık: 2 işlemcili ve 4 GB'lık yeni bir Debian 13 (ARM), on dakika sessizlik, sonra toplam bellek eksi kullanılabilir bellek; birkaç kez ölçülüp ortadaki değer alındı. DreamHost 20 Ekim 2026'da, biz 31 Aralık 2026'da ölçtük. DreamHost'un boş Debian'ı 210 MB, bizimki 205 MB kullanıyordu; yani iki ölçüm birbirine uyuyor.

## Karşılaştırmanın anlatmadıkları

- **Herkes aynı şeyle başlamıyor.** CloudPanel, Virtualmin ve HestiaCP veritabanıyla başlar. HestiaCP'de e-posta ve virüs süzgeci de var; yalnızca süzgeç 981 MB kullanıyor. Gockpit yalnızca web sunucusuyla başlar, veritabanını ve e-postayı gerektiğinde ekler. O zaman o da daha çok bellek kullanır.
- **Bu, boştaki hâli.** Siteler ve ziyaretçiler her panelde bellek ister, genellikle panelden çok daha fazla.
- Her biri tek tür makinede, tek kurulumla ölçüldü.

Kendi sunucunuzda görmek için bir şey eklemeden önce ve sonra şunu çalıştırın:

```
free -m
```

## Peki cPanel ve Plesk?

[Panelica](https://panelica.com/blog/server-panel-performance-benchmark-2026-panelica-cpanel-plesk-directadmin) adlı başka bir panelin yapımcısı Mart 2026'da çeşitli yerlerden sayılar derledi: boştayken cPanel için 800–1.500 MB, Plesk için 600–1.200 MB. Bunlar ölçüm değil, kabaca bir fikir: aynı liste CloudPanel için DreamHost'un ölçtüğünden düşük değer veriyor.

Nasıl yapıldığını anlatan bir ölçüm bilmiyoruz. Üreticilerin istediği en az bellek şöyle:

| | En az |
|---|---|
| [cPanel & WHM](https://docs.cpanel.net/installation-guide/system-requirements-almalinux/) | 2 GB, önerilen 4 GB |
| [Linux için Plesk](https://docs.plesk.com/en/release-notes/system-requirements/) | 1 GB ve 1 GB takas alanı |

Bu, sunucuda olması gereken bellektir; panelin kullandığı değil. Bu yüzden yukarıdaki rakamlarla yan yana konmaz. Gockpit için biz 1 GB istiyoruz.

Bu sitede daha önce cPanel için yaklaşık 920 MB, Plesk için 500 ile 700 MB yazıyordu. Rakamların geldiği sayfa artık bunları yazmıyor, biz de kaldırdık.
