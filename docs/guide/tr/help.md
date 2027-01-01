---
title: Bir şey çalışmıyorsa
short: Yardım
description: Sık sorulanlar: site açılmıyor, sertifika gelmiyor, iletiler spam klasörüne düşüyor ya da siz dışarıda kaldınız.
---
## Önce doktora sorun

**Doktor**'u açın ya da şunu çalıştırın:

```
gockpit doctor
```

Servislere, diske, portlara, sertifikalara ve web sunucusunun ayarlarına bakar, yanlış olanın nasıl onarılacağını söyler. Onarmadan önce ne yapacağını okursunuz. Müşterilere ait hiçbir şeyi silmez.

## Site açılmıyor

1. Ad buraya geliyor mu? `A` kaydı bu sunucunun adresi olmalı. [Alan adları](domains.md) gösterir. Değişiklik birkaç saat sürebilir.
2. Sayfa boş mu ya da 502 mi yazıyor? O zaman sitenin programı çalışmıyor. Günlüğüne bakın: `gockpit logs example.com`
3. Yalnızca bir ziyaretçi mi giremiyor? `gockpit sites try example.com ADRES`, hangi kuralın durdurduğunu söyler.

## Sertifika gelmiyor

Neredeyse her zaman ad henüz bu sunucuya gitmiyordur ya da 80 numaralı port sunucu firmanızda kapalıdır. Başka yere giden eski bir `AAAA` kaydı da buna yol açar. Sonra: `gockpit ssl example.com`

## İletilerim spam klasörüne düşüyor

**E-posta**'da alan adını, sonra **DNS ve sertifika**'yı açıp **Denetle**'ye basın. Sunucu firmanızdan sunucunuzun ters adını ayarlamasını da isteyin. Devamı [E-posta](email.md) sayfasında.

## Parolamı unuttum

Panel e-posta gönderebiliyorsa giriş sayfasında bunun için bir bağlantı vardır. Yoksa sunucuda:

```
gockpit password siz@example.com
```

İkinci adım için kullandığınız telefonu mu kaybettiniz? Sonuna `--drop-code` ekleyin.

## Dışarıda kaldım

Güvenlik duvarı ve VPN, onaylamadığınız değişikliği kendiliğinden geri alır. Yine de dışarıda kaldıysanız SSH ile girin:

```
gockpit vpn off
gockpit firewall unban ADRESİNİZ
```

## Disk doldu

Sunucunun sayfası diskin nasıl dolduğunu gösterir. Çoğu zaman nedeni aynı diskteki eski yedeklerdir: onları başka bir yere taşıyın ve burada daha az tutun. Sildikleriniz çöp kutusunda 30 gün bekler ve o zamana kadar yer kaplar.

## GitHub bu adrese saatte yalnızca birkaç kez yanıt veriyor

Bazı programlar ve güncellemeler GitHub'dan gelir. GitHub adrese göre sayar, aynı firmadaki sunucular ise çoğu zaman aynı adresi paylaşır. Bir saat beklemek yeter. Sık sık oluyorsa GitHub'da hiçbir yetkisi olmayan bir anahtar oluşturun ve iki servise de verin:

```
systemctl edit gockpit
systemctl edit gockpit-engine
```

Her birine şu iki satırı yazın:

```
[Service]
Environment=GITHUB_TOKEN=ANAHTARINIZ
```

Sonra `systemctl restart gockpit-engine gockpit` çalıştırın. Anahtar yalnızca GitHub'a gönderilir.

## Henüz olmayanlar

İngilizce, Türkçe, Almanca ve İspanyolca dışındaki diller, eklenti kataloğu, site oluşturucunun mağazasında kartla ödeme ve siteleri dünyanın başka yerlerinden izleme.
