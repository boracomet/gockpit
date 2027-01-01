---
title: Tek panelde birkaç sunucu
short: Sunucular
description: Tek komutla ikinci sunucu ekleyin, hesapları sunucular arasında taşıyın ve ne kadar yoğun olduklarını izleyin.
---
## Sunucu ekleyin

1. **Sunucular**'ı açıp **Sunucu ekle**'ye basın. Yeni makine boş olmalı; Debian 12 ve üstü ya da Ubuntu 22.04 ve üstü.
2. Panel bir komut gösterir. Onu yeni makinede root olarak çalıştırın.
3. Birkaç dakika sonra sunucu listede durur.

İki sunucu artık birbirinin anahtarını bilir. Onlarla başka kimse konuşamaz. Aralarında 8444 numaralı port açık olmalı.

Bir panelin bütün sunucularında aynı tür işlemci olmalı: hepsi Intel ve AMD ya da hepsi ARM.

## Kim nerede duruyor

Hesabı açarken sunucuyu seçersiniz. Hesap, her şeyiyle tek sunucuda durur.

## Hesabı taşıyın

```
gockpit accounts move anna@example.com sunucu-2
```

Dosyalar, veritabanları ve e-posta birlikte gider. Site yalnızca son kısa kopyalama sırasında kapalı kalır. Eski sunucu, siz oradaki kopyayı silene kadar ziyaretçileri ve iletileri yenisine aktarır. DNS başka yerdeyse müşteri hangi kaydı değiştireceğini okur.

## Ne kadar yoğun?

Sunucunun sayfası işlemciyi, belleği, diski ve trafiği bir günden bir yıla kadar gösterir; diskin kaç günde dolacağını da. Hangi düzeyden sonra haber istediğinizi söyleyin. Haber e-posta, Telegram, Slack ya da Discord ile gelir; **Bildirimler**'e bakın.

## Web sunucusunu seçin

Alışılmış olan nginx'tir. Apache ve OpenLiteSpeed onun yanında çalışabilir; her sitenin kendi web sunucusu olur. Ya da her şey için yalnızca birini kullanırsınız. Bunu yöneticiler sunucunun sayfasında seçer.
