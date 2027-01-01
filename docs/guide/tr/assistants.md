---
title: Yapay zekâ ile çalışın
short: Yapay zekâ
description: Claude Code, Codex, Cursor ya da MCP bilen başka bir programı bağlayın. Yalnızca bakabilir ya da değiştirebilir.
---
Zaten kullandığınız yapay zekâya ne istediğinizi söyleyin, panelde o yapsın: günlük okusun, sitenin neden yavaş olduğunu bulsun, site kursun.

## Bağlayın

1. Panelin **Ayarlar** altında kendi adı olmalı. Programların çoğu gerçek sertifika olmadan bağlanmaz.
2. **Yapay zekâ**'yı açıp programınızı seçin ve **Bağla**'ya basın.
3. Ne yapabileceğini seçin: **Yalnızca baksın** ya da **Baksın ve değiştirsin**.
4. Panelin gösterdiğini programınıza yapıştırın.

Program kendi uygulama parolasını alır. Sizin parolanız sizde kalır.

## Ne görebilir

Sizin gördüğünüzü görür, fazlasını değil. Müşterinin yapay zekâsı yalnızca o müşterinin alanını görür. Yöneticiler değiştirme izni vermeden önce iki kez düşünsün: onlarınki bütün sunucuya ulaşır.

Okuduğu şey, yapay zekânın arkasındaki şirkete gider. İçinde parola olan dosyalar da buna dahildir.

**Etkinlik**, her değişikliğin yanında adını gösterir. Listeden kaldırınca o an dışarıda kalır.

## Sertifika olmadan

Komut başlatabilen programlar için, root olarak SSH üzerinden:

```
ssh root@panel.example.com gockpit mcp --look
```

`--look` ile yalnızca bakabilir.

## Kendi programlarınız için

Aynı işlemler yapay zekâ olmadan da çalışır. Uygulama parolasıyla `/api` adresine bir ad ve alanlarını JSON olarak gönderin. `GET /api` hepsini OpenAPI olarak anlatır.
