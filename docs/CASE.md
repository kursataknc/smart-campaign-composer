# Case brief: Smart Campaign Composer (Insider One, AI Developer Case Study 2026)

Source text kept in the original language. Referenced by CLAUDE.md so it need not be re-pasted into sessions.

Pazarlamacının doğal dille yazdığı bir kampanya isteğini Claude ile hedef kitleye ve SMS ve email mesajlarına çeviren; onaya sunan ve gönderip durumunu canlı gösteren uçtan uca bir sistem. Frontend Vue.js, backend Go veya PHP, LLM Claude API, teslim 7 gün.

## Örnek brief
"Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun."

## Akış
1. **Kitle çıkarılır:** Claude brief'ten bir segment kuralı üretir, arayüz kaç kişiye gideceğini gösterir.
2. **Mesajlar üretilir:** SMS ve email içeriği ekrana stream edilerek akar.
3. **İnsan onaylar:** Önizler, gerekirse düzenler, onaylar.
4. **Gönderilir:** Mesajlar kuyruk üzerinden mock provider'a gider.
5. **Canlı izlenir:** Dashboard gönderim durumunu gösterir.

Gerçek kimseye mesaj gitmez: alıcılar sahte kullanıcılar, gönderim mock provider'a.

## Fonksiyonel gereksinimler
- **Kitle:** Claude'un ürettiği segment kuralı backend'de doğrulanır; LLM çıktısı doğrudan SQL olarak çalıştırılmaz. İzni olmayan kullanıcıya o kanaldan mesaj gönderilmez.
- **İçerik:** SMS en fazla 160 karakter, email konusu en fazla 80 karakter. `{{first_name}}` gibi kişiselleştirme değişkenleri desteklenir.
- **Gönderim:** Asenkron kuyruk, kanal başına saniyede en fazla 100 mesaj. Aynı kişiye aynı mesaj iki kez gitmez. Retry stratejisi tasarlanacak.
- **Takip:** Canlı gönderim durumu, metrics ve health check endpoint'leri.

## AI gereksinimleri
- **Doğrulama:** Claude çıktısı yapılandırılmış (JSON) olmalı ve backend'de kontrol edilmeli.
- **Test edilebilirlik:** Testler gerçek API key olmadan, mock bir LLM ile çalışmalı.

## Kaynaklar
- API key `.env` içindeki `ANTHROPIC_API_KEY`'den okunur; repoya `.env.example` eklenir.
- Birkaç bin kullanıcılık sahte seed (ad, email, telefon, şehir, alışveriş geçmişi, kanal izinleri...).
- Mock SMS/email provider: zaman zaman hata, gecikme ve 429 döndürmeli.

## Teslim edilecekler
GitHub/GitLab repo; `docker compose up` ile tek komut kurulum (seed + mock provider dahil); `make test`; README.md (kurulum + kısa mimari); DECISIONS.md (kararlar ve nedenleri); `ai-sessions/` (Claude session export'ları, API key ve kişisel bilgiler temizlenmiş).

Kapsam notu: Her şeyi yapmak yerine çekirdek akışı sağlam yapmak tercih edilir. Yetiştirilemeyenler README'de belirtilir.

## Bonus (isteğe bağlı)
Zamanlanmış gönderim, A/B varyantları, kullanıcının diline göre içerik, CI pipeline.

## Değerlendirme
LLM entegrasyonu 25%, Mimari ve kararlar 20%, Backend güvenilirliği 20%, Frontend 20%, Test ve kod kalitesi 15%. Session kayıtları AI kullanım miktarına göre değil, problemi nasıl ele aldığına ve AI çıktısını nasıl doğruladığına göre okunur. Sonraki adım: 30 dakikalık review görüşmesi.
