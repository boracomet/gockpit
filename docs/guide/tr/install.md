---
title: Gockpit'i kurun
short: Kurulum
description: Tek komut paneli boş bir sunucuya kurar. Sunucuda ne gerekir, ilk giriş nasıl yapılır ve panel nasıl kaldırılır.
---
> Bu erken bir sürüm. Gerçek siteleri taşımadan önce kaybetseniz üzülmeyeceğiniz bir sunucuda deneyin.

## Ne gerekir

- Debian 12 ya da 13, ya da Ubuntu 22.04 ya da 24.04 kurulu boş bir sunucu.
- En az 1 GB bellek. Veritabanı ve e-posta da çalışacaksa 2 GB alın.
- root parolası ya da anahtarı. Bunu sunucuyu aldığınız firma verir.

Üzerinde başka panel olmayan bir sunucu seçin. Gockpit web sunucusunu kendisi kurar; iki panel birbirine karışır.

## Sunucuya kurun

SSH ile girip şu iki satırı çalıştırın:

```
curl -fsSLO https://github.com/boracomet/gockpit/releases/latest/download/install.sh
sh install.sh
```

Betik, programı başlatmadan önce imzasını denetler. Sonunda bir adres, bir e-posta adresi ve bir parola görürsünüz:

```
Hazır. Tarayıcınızda bu adresi açın:

  https://203.0.113.10:8443
```

Parola yalnızca bir kez gösterilir. Bir yere yazın.

## İlk giriş

Tarayıcınız bir kez uyarır. Panelin henüz bir adı olmadığı için kendi ürettiği sertifikayı kullanır. Yine de devam edin.

Sonra üç şey yapın:

1. **Ayarlar**'ı açıp bu sunucuya bir ad verin, örneğin `panel.example.com`. Bu ad sunucunuza gitmeli. Panel o zaman gerçek bir sertifika alır ve uyarı kalkar.
2. **Hesabım**'ı açıp ikinci adımı ekleyin: telefondan bir kod ya da geçiş anahtarı.
3. **Yedekler**'de **Yerler ve zamanlar**'ı açıp panelin kendi yedeği için bir parola oluşturun. Nedeni [Yedekler](backups.md) sayfasında.

Şimdi [ilk web sitenizi oluşturun](first-site.md).

## Güncellemeler

Yeni sürüm çıkınca panel gösterir. Tek tıkla ya da şu komutla gelir:

```
gockpit update
```

Yeni sürüm yanıt vermezse eskisi, verileriyle birlikte geri gelir.

## Paneli kaldırın

```
gockpit uninstall
```

Web siteleri, veritabanları ve posta kutuları kalır ve çalışmayı sürdürür. Ama o andan sonra sertifikaları yenileyen, yedek alan ve güncelleme kuran kimse olmaz. Sertifikaların süresi en geç 90 gün içinde dolar. Paneli sonra yeniden kurarsanız var olan hesapları bulur.
