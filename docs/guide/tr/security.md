---
title: Güvenlik
short: Güvenlik
description: İkinci adım, güvenlik duvarı, panel için VPN, site başına ülke ve kurallar, panelin kendiliğinden yaptıkları.
---
## Önce bunları yapın

1. **İkinci adım.** **Hesabım** altında telefondan bir kod ya da geçiş anahtarı ekleyin. **Giriş ayarları** altında başkalarından da isteyebilirsiniz.
2. **Panele bir ad.** **Ayarlar** altında. Geçiş anahtarları bunu ister.
3. **Sunucudan uzakta bir yedek.** [Yedekler](backups.md) sayfasına bakın.

Açık kalan diğer konuları **Doktor** listeler; her birinin nedenini, güvenliyse düğmesini de gösterir.

## Güvenlik duvarı

**Güvenlik** altında, listede olmayan bütün portları kapatırsınız. Yeni kurallar bir dakika denemede kalır. Onaylamazsanız eskileri geri gelir; böylece kendinizi dışarıda bırakamazsınız. SSH ve panel hep açık kalır.

Parola tahmin etmeye çalışan kendiliğinden engellenir.

## Paneli VPN arkasına alın

O zaman panel, biri parolayı bilse bile yalnızca izin verdiğiniz cihazlarda açılır. Web siteleri herkese açık kalır.

1. **Güvenlik**'te **Paneli VPN arkasına al**'ı açıp **VPN'i kur**'a basın. Bu henüz hiçbir şeyi kapatmaz.
2. Cihazınızı ekleyin. Telefon bir kare kod okur, bilgisayar bir dosya alır. iPhone, Android, Mac, Windows ve Linux için adımlar orada yazar.
3. VPN'i açın ve paneli gösterilen adresten açın.
4. Dışarıyı kapatın. Önce bir dakikalığına denemede kapanır.

Tailscale ya da şirketinizin VPN'i de olur. Bir gün dışarıda kalırsanız sunucuda şunu çalıştırın:

```
gockpit vpn off
```

## Her site için ayrı

- **Ülkeler:** yalnızca bazıları ya da bazıları dışında herkes.
- Adrese, ülkeye, sayfaya ve robota göre **kurallar**; yukarıdan aşağıya okunur. WordPress için hazır olanlar var.
- **Saldırı süzgeci** (OWASP kurallarıyla ModSecurity) ve istek sınırı.
- Sitenin ya da bir klasörün önüne parola.

Bir ziyaretçinin girip giremeyeceğini deneyin:

```
gockpit sites try example.com 198.51.100.7
```

## Kendiliğinden olanlar

- Her müşteri ayrı bir kullanıcıdır. Her site, kendi sınırlarıyla kendi kapalı alanında çalışır.
- Gördüğünüz sayfanın sunucuda hiçbir hakkı yoktur. İşi ikinci bir program yapar ve yalnızca belirli görevleri bilir.
- İnternetten gelen programlar kullanılmadan önce sağlama değeri ya da imzayla denetlenir.
- Güvenlik güncellemeleri her gece kendiliğinden kurulabilir.
