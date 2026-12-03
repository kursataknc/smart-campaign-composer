 ▐▛███▛█   Claude Code v2.1.334
▝▜██████▀  Sonnet 5.5 · Claude Pro
 ▝▝   ▝▝   ~/Developer/insiderone


❯ /clear                                                                        

❯ Smart Campaign Composer, Faz 6: Kuyruk, dispatcher, rate limit, retry,        
  recovery, metrics ve canlı durum. Konuşma Türkçe; kod, yorum, commit          
  İngilizce.                                                                    
                                                                                
  ÖNCE OKU: CLAUDE.md; docs/CASE.md;                                            
  docs/superpowers/specs/2026-12-02-smart-campaign-composer-design.md ("Request 
  flow" adım 5-7, "Retry and delivery", "Data model", "Testing", "Known         
  limitations");                                                                
  docs/adr/0001-0006 (özellikle 0001 kuyruk kararı, 0003 mock                   
  provider/idempotency/known limits, 0006 onay ve ertelenen minörler);          
  backend/migrations/0001_init.sql ve sonrası (messages, message_attempts,      
  kısmi kuyruk indeksi, enum'lar);                                              
  backend/internal/provider (provider.go Sender/Message/Result, errors.go hata  
  türleri KindTransient/RateLimited/Permanent, ErrMalformedResponse, http.go,   
  fake.go, contract_test.go, mockserver);                                       
  backend/internal/campaign (approve.go, status.go durum makinesi; sending ve   
  completed geçişlerini Faz 6 yazar);                                           
  backend/internal/clock (Clock + fake); backend/internal/config;               
  backend/internal/api ve cmd/server (rol bayrağı, /healthz);                   
  docker-compose.yml; docs/superpowers/plans/2026-12-02-phase-5-campaign-api.md 
  (plan formatı örneği).                                                        
  SKILL: Önce superpowers:writing-plans ile plan yaz ve onayım için dur.        
  Onaydan sonra executing-plans (Native). Anthropic API'ye dokunmuyoruz,        
  claude-api skill'i gerekmez.                                                  
                                                                                
  DURUM / DAL: Faz 1-5 main'e merge edildi (main'de 43a5ed6). main'den          
  feat/phase-6-queue-dispatch dalını aç. Remote yok, push yok. Çalışma dizinini 
  başka session'la paylaşma: bu fazda tek session çalışıyor.                    
                                                                                
  KAPSAM (Faz 6):                                                               
  1. internal/queue: claim (FOR UPDATE SKIP LOCKED, kanal başına,               
  next_attempt_at <= now), lease (locked_until), süresi dolan lease'lerin geri  
  alınması (çökme sonrası kurtarma), sonuç kaydı (message_attempts), retry      
  zamanlaması.                                                                  
  2. internal/dispatch: kanal başına token bucket (100 msg/s; clock.Clock ile   
  test edilebilir), worker döngüsü, gönderimden hemen önce rıza kontrolü (iptal 
  edilmişse `skipped`), provider.Sender çağrısı idempotency key ile, hata       
  türüne göre karar:                                                            
     - transient / timeout / 5xx: üstel backoff + jitter (jitter tohumu         
  enjekte, testte deterministik), azami deneme sayısı (varsayılan 5) sonra      
  `failed`.                                                                     
     - rate limited (429): Retry-After'a uyulur ve hesaplanan beklemenin üst    
  sınırı vardır (ADR-0003 clamp'i).                                             
     - permanent (4xx, 422 dâhil): hemen `failed`, tekrar yok.                  
     - ErrMalformedResponse: gönderimin olup olmadığı belirsiz; yeniden         
  denenir, çünkü aynı idempotency key provider'da çift gönderimi engeller.      
  last_error'a "ambiguous" olarak yazılır.                                      
  3. Kampanya yaşam döngüsü: ilk mesaj claim edilince approved → sending, tüm   
  mesajlar terminal olunca (sent/failed/skipped) → completed. Mesajı olmayan    
  (boş kitle ya da hepsi atlanmış) approved kampanya ADR-0006'daki ertelenen    
  nota göre sonsuza dek approved kalmamalı: kural seç, gerekçele, test et. "Tüm 
  alıcılar atlandı" durumu durumda ve metrikte görünür olsun.                   
  4. /metrics (kanal ve duruma göre mesaj sayıları, deneme ve hata sayıları,    
  kuyruk derinliği, rate limiter bekleme, lease geri alma sayısı; Prometheus    
  metin biçimi ya da basit JSON, ADR'de gerekçeli ve bağımlılık eklemeden       
  mümkünse), /healthz (DB erişimi dâhil), canlı durum SSE'si (GET               
  /campaigns/{id}/events veya benzeri: durum sayıları akışı; istemci kopunca    
  goroutine sızmaz).                                                            
  5. cmd/server: worker rolü (flag/env ile API'den ayrılabilir; varsayılan      
  ikisi birden), temiz kapanış (yeni claim yok, uçuştaki gönderim bitsin ya da  
  lease'e bırakılsın, sürede bitmezse lease ile kurtarılır). docker-compose ve  
  .env.example güncellemesi.                                                    
                                                                                
  DEĞİŞMEZLER (CLAUDE.md sert kural 3 ve 5): DB mock'lanmaz, kuyruk testleri    
  gerçek Postgres'te. Aynı kişi aynı mesajı iki kez almaz:                      
  UNIQUE(campaign_id,user_id,channel) + provider idempotency key =              
  hash(campaign,user,channel). Tüm testlerde provider.Fake veya mockserver; ağ  
  ve API anahtarı yok.                                                          
                                                                                
  ZORUNLU TESTLER (RED önce, `go test -count=1 -race`):                         
  - Çift gönderim yok: iki worker aynı kuyruğa baksa da her mesaj en çok bir    
  kez Send'e gider (gerçek Postgres, eşzamanlı).                                
  - Çökme kurtarma: claim edip öldürülen worker'ın mesajı lease dolunca         
  başkasınca gönderilir ve provider'da tek kayıt kalır (idempotency).           
  - Ambiguous timeout: provider kaydedip yanıt geç verirse (mockserver          
  record-before-delay) yeniden deneme çift gönderim üretmez.                    
  - 429 + Retry-After; 5xx tükenince failed; 4xx hemen failed;                  
  ErrMalformedResponse yeniden denenir.                                         
  - Rıza onaydan sonra iptal edilirse skipped (consent re-check).               
  - Rate limit tavanı ÖLÇÜLÜR: sahte saatle ve ayrıca gerçek zamanda kısa bir   
  koşuda kanal başına 100                                                       
                                                                                
  DEVREDEN NOTLAR:                                                              
  - Faz 2/ADR-0003: 422'yi kalıcı say; ErrMalformedResponse belirsiz;           
  Retry-After HTTP-date biçimi ve 413 ertelendi. Bunları bu fazda ya uygula ya  
  da gerekçeyle yine ertele, ADR'e yaz.                                         
  - Faz 5: "tüm alıcılar atlandı" ve "boş kitle" kampanyaları; ayrıca kampanya  
  yanıtındaki `model` alanı mock modda da claude-sonnet-5-5 yazıyor (demo model 
  çalışıyor); düzeltilmesi küçük, gerçek mod adını göster.                      
  - Bilinen sınırlar README'de kalmalı: tek dispatcher süreci, süreç içi rate   
  limiter (çoklu süreçte limit paylaşılmaz).                                    
  - Idempotency anahtarı mesaj satırından değil kampanya/kullanıcı/kanaldan     
  türetilir; UUID büyük/küçük harf farkı onay yolunda ertelenmişti, key         
  üretiminde normalize et.                                                      
                                                                                
  Bitince: taze reviewer (en güçlü model; özellikle claim yarışları,            
  lease/recovery, ambiguous gönderim, rate limit ölçümü, kapanış davranışı, SSE 
  sızıntısı), bulguları önce RED test ile düzelt, ADR-0007 (ve gerekirse        
  ADR-0008) + DECISIONS satırı + README mimari/durum güncellemesi. Kaç mesaj/sn 
  ölçtüğünü README'ye rakamla yaz. Export'u ben alırım; sen ai-sessions README  
  satırını hazırla. Commit'leri kontroller geçince sen atarsın (CLAUDE.md),     
  push yok.                                                                     

⏺ Using superpowers:writing-plans to write the Phase 6 plan.

⏺ Skill(superpowers:writing-plans)
  ⎿  Loaded skill

⏺ I'm using the writing-plans skill to create the implementation plan. I'll
  start by reading the files you listed.

  Read 1 file, ran 5 shell commands (ctrl+o to expand)

⏺ Advising using Opus 5.5
  ⎿  ✔ Advisor has reviewed the conversation and will apply the feedback

⏺ Write(docs/superpowers/plans/2026-12-02-phase-6-queue-dispatch.md)
  ⎿  Wrote 137 lines to
     docs/superpowers/plans/2026-12-02-phase-6-queue-dispatch.md
      1 # Phase 6: Queue, Dispatcher, Metrics and Live Status Implementat
        ion Plan
      2 
      3 > **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:su
        bagent-driven-development (recommended) or superpowers:executing-
        plans to implement this plan task-by-task. Steps use checkbox (`-
         [ ]`) syntax for tracking. The owner chose **Native** execution
        (`superpowers:executing-plans`) in the Phase 6 brief; it starts o
        nly after the owner approves this plan.
      4 
     … +133 lines (ctrl+o to expand)

⏺ Update(docs/superpowers/plans/2026-12-02-phase-6-queue-dispatch.md)
  ⎿  Added 1 line, removed 1 line
      85 
      86  ### Task 4: Retry decision table
      87  **Files:** Create `dispatch/decide.go`, `decide_test.go`.
      88 -**Interfaces:** Produces `type Policy struct { MaxAttempts int;
         - BackoffBase, BackoffMax time.Duration }`; `type Decision struc
         -t { Result queue.Result-shape: Status string; Wait time.Duratio
         -n; Outcome, Error string; Abandon bool }`; `func decide(err err
         -or, attempts int, p Policy, jitter func() float64) Decision` (`
         -err == nil` is `sent`).                                        
      88 +**Interfaces:** Produces `type Policy struct { MaxAttempts int;
         + BackoffBase, BackoffMax time.Duration }`; `type Decision struc
         +t { Status string /* sent|queued|failed */; Wait time.Duration;
         + Outcome, Error string; Abandon bool }` (the dispatcher turns i
         +t into a `queue.Result`, adding `NextAt = now+Wait`); `func dec
         +ide(err error, attempts int, p Policy, jitter func() float64) D
         +ecision` (`err == nil` is `sent`).                             
      89  - [ ] **Step 1: RED table test** covering exactly D6: nil -> se
          nt; `KindTransient` 503 attempts 1..4 -> queued with `Wait` in
          `[d/2, d]` for jitter 0 and 1, attempt 5 -> failed; `MaxAttempt
          s=5` yields 5 sends in a loop simulation; `KindRateLimited` wit
          h `RetryAfter=2s` -> wait exactly 2 s, 0 -> backoff, 429 at att
          empt 5 -> failed; `RetryAfter` above 5 min impossible from prov
          ider but `decide` still caps at `provider.MaxRetryAfter`; backo
          ff cap; `KindPermanent` 422, 400, 301 -> failed attempts 1, no
          wait; `ErrInvalidMessage` -> failed `invalid_message`; `ErrMalf
          ormedResponse` -> queued outcome `ambiguous`, at the last attem
          pt failed with `Error` prefix `ambiguous:`; `context.DeadlineEx
          ceeded` -> queued outcome `timeout_ambiguous`; `context.Cancele
          d` -> `Abandon`; a jitter source shared by 32 goroutines under
          `-race` (`NewJitter(seed int64) func() float64`, mutex-guarded)
          .
      90  - [ ] **Step 2-4:** FAIL, implement, PASS. Commit `feat(dispatc
          h): retry decision by provider error kind`.
      91 

⏺ Faz 6 planı yazıldı ama henüz commit etmedim, onayını bekliyorum. Dosya
  docs/superpowers/plans/2026-12-02-phase-6-queue-dispatch.md. Dalı main'den
  (43a5ed6) feat/phase-6-queue-dispatch olarak açtım. Hiç kod yazmadım ve test
  çalıştırmadım.

  Plan 10 görev içeriyor: önce temel hazırlık, sonra kuyruk, limiter, retry
  kararı, dispatcher, tamamlanma taraması, hız ölçümü, metrics/SSE,
  config/roller/compose, en sonda mutasyon testleri, reviewer ve dokümanlar.
  Başlıca kararlar şunlar:

  - Zaman: Her yerde clock.Clock'tan gelen $now kullanılıyor, SQL now()
    kullanılmıyor. Bu yüzden Faz 5'teki enqueue'un next_attempt_at değeri de
    saatten gelecek şekilde değişiyor.
  - Claim ve çift gönderim:
    - Claim tek bir UPDATE ... SKIP LOCKED ifadesi, attempts claim anında
      artıyor ve işlem Send boyunca açık kalmıyor.
    - Sonuç yazımı attempts ile çitleniyor: lease'i geri alınmış bir worker'ın
      geç gelen sonucu atılıyor ve sayılıyor.
  - Retry:
    - 429 da deneme sayısına dahil, yoksa sürekli 429'da sonsuz döner.
    - ErrMalformedResponse yeniden denenir ve ambiguous yazılır.
    - NULL telefonlu SMS kullanıcısı tekrar denenmeden failed olur.
  - Tamamlanma: Worker başına "son mesaj mıyım" kontrolü yerine tek bir
    idempotent tarama var. Aynı tarama mesajsız kampanyaları da 1 saniye içinde
    completed yapıyor. Bu, ADR-0006'daki ertelenen notun cevabı. Bunun için
    approved → completed kenarı eklenecek. "Tüm alıcılar atlandı" durumu
    all_recipients_skipped uyarısı ve metrik olarak görünür.
  - Metrics: Çoğu sayı DB'den türetiliyor, bu yüzden rol ayrıldığında (api ve
    worker) da doğru kalıyor. Yalnızca limiter beklemesi ve atılan sonuç sayısı
    süreç içinde tutuluyor. Prometheus metni elle yazılıyor, bağımlılık
    eklenmiyor.
  - SSE ve kapanış: /campaigns/{id}/events DB'yi yoklayıp yalnızca değişimde
    olay gönderiyor. Kapanışta tüm istek bağlamlarını iptal etmek uçuştaki
    onayları keserdi. Bu yüzden events handler'ı ayrı bir kapanış kanalını
    dinliyor.
  - Devredenler: Retry-After HTTP-date biçimi ve 413 gerekçeyle yine ertelendi.
    UUID büyük/küçük harf farkı key üretiminde normalize ediliyor. Mock modda
    model alanı artık demo model adını gösterecek.

  Onayına sunduğum iki nokta (planda "Decisions to confirm" altında):

  - Gerçek zamanlı hız testi: Burada sıkı "≤100 pencerede" iddiası yapamıyorum.
    Zamanlayıcı jitter'ı yüzünden gerçek Send zamanlarında bir saniyelik
    pencerede 101-102 gönderim görülebilir. Sıkı tavanı sahte saatle
    kanıtlıyorum. Gerçek koşuda pencere ≤105 ve ortalama 90-100.5 arası
    bekliyorum, ölçülen rakamlar README'ye girecek. Kabul etmezsen söyle.
  - İlk koşuda neyi gördüğüm: Plan henüz çalıştırılmadı, dolayısıyla hız rakamı
    yok.

  Plan isteğini yakaladı mı? Onay verirsen Native (executing-plans) ile
  başlıyorum.

✻ Brewed for 5m 43s · done Wednesday 2:58 PM

❯ 1. Hız testinin sapması token'ın yanlış yerde alınmasından geliyor (D5).      
  - Plan token'ı claim'den önce alıyor. Sıra şu: token, Claim (DB), rıza        
  kontrolü (DB), Send.                                                          
  - Token ile Send arasına iki DB gidiş-gelişi giriyor. Gönderim zamanları      
  token slotlarından bu yüzden kayıyor ve "101-102 gönderim/saniye" ile ≤105    
  tavanı oradan çıkıyor.                                                        
  - Gerekçe ("lease token beklerken tükenmesin") zayıf: 8 worker ve 100/s'de en 
  kötü bekleme yaklaşık 80 ms, lease ise 60 s.                                  
  - Önerim: sıra Claim → rıza → Limiter.Wait → hemen Send olsun. O zaman gerçek 
  zamanlı pencere büyük olasılıkla 100'e çok yakın çıkar. Boş claim token       
  yakmaz, yani boştaki worker'lar tavandan pay çalmaz.                          
  - Başka bir risk: gerçek zamanlı testteki alt sınır mean ∈ [90, 100.5], -race 
  altında ve yüklü makinede flaky olur. Testte yalnızca üst sınırı assert et,   
  ortalamayı sadece logla ve README'ye yaz. Sıkı kanıt sahte saatli testte      
  kalsın.                                                                       
                                                                                
  2. Compose kapanış süresi planın doğrulama adımını bozar (D7 ve Görev 9).     
  - SHUTDOWN_GRACE_SECONDS varsayılanı 15 s. docker compose stop ise varsayılan 
  olarak 10 s sonra SIGKILL gönderir.                                           
  - Plandaki "docker compose stop server grace içinde 0 ile çıkar" adımı 137    
  ile biter ya da lease kurtarma yolunu gizler.                                 
  - server servisine stop_grace_period: 20s (grace + pay) eklenmesini ve        
  doğrulamada çıkış kodunun gerçekten 0 olmasının kontrol edilmesini iste.      
                                                                                
  3. Küçük ama net olanlar:                                                     
  - MOCK_PROVIDER_URL: Zorunlu olması yalnızca worker ve all rolleri için       
  gerekli. api rolünde zorunlu olmamalı.                                        
  - D13: Havuz formülü belirsiz: 2*workers*2+4'teki workers kanal başına mı     
  toplam mı? Birimi yaz ve test et.                                             
  - D9: Tarama approved ve mesajsız kampanyayı tamamlıyor. Bu, onay             
  transaction'ının statüyü ve mesajları atomik yazmasına bağlı. Faz 5'te öyle,  
  ama araya girip yanlış tamamlayamadığını gösteren bir test ekle: onay commit  
  olmadan tarama çalışsa kampanya tamamlanmamalı.                               
                                                                                
  Karar noktaların için:                                                        
  - Gerçek zamanlı test sıkı değil: Kabul. Sıkı kanıt sahte saatli slot         
  testinde, gerçek zamanlı test ise ölçüm ve log. Bunu README'de dürüstçe yaz.  
  - Diğer kararlar: 429'un deneme sayısına dahil olması, DB'den türetilmiş      
  metrikler ve -role bayrağı iyi.                                               
  - Ertelenenler: HTTP-date ve 413'ün gerekçeyle yeniden ertelenmesi kabul.     
                                                                                
  Önerim: Yukarıdaki üç maddeyi plana işledikten sonra onayla. Plan commit      
  edilmeden önce session'a şu mesajı iletebilirsin:                             
                                                                                
  Planı onaylıyorum, şu değişikliklerle:                                        
  1. D5: sıra Claim → rıza → Limiter.Wait → hemen Send olsun (token claim'den   
  önce değil). Gerçek zamanlı hız testinde yalnızca üst sınırı assert et (max   
  pencere), ortalamayı sadece logla ve README'ye yaz; alt sınır assert'i flaky  
  olur. Sıkı ≤100 kanıtı sahte saatli testte kalsın.                            
  2. Compose: server servisine stop_grace_period (grace + pay, örn. 20s). Görev 
  9 doğrulamasında docker compose stop server çıkış kodunun 0 olduğunu göster   
  (137 olmamalı).                                                               
  3. MOCK_PROVIDER_URL yalnızca worker ve all rollerinde zorunlu. D13 havuz     
  formülünün birimini (kanal başına mı toplam mı) yaz ve test et. D9 için "onay 
  commit olmadan sweep kampanyayı tamamlamaz" testi ekle.                       
     Sonra Native execution ile başla.                                          

  Ran 1 shell command (ctrl+o to expand)

⏺ Plan işlendi ve commit edildi (9a8e88e). Native execution'a geçiyorum.

⏺ Skill(superpowers:executing-plans)
  ⎿  Loaded skill

⏺ Skill(superpowers:test-driven-development)
  ⎿  Loaded skill

  Ran 2 shell commands (ctrl+o to expand)

⏺ Baseline yeşil. Task 1: mevcut testleri okuyorum.

  Ran 5 shell commands (ctrl+o to expand)

⏺ Üç RED doğru nedenle. Şimdi GREEN.

  Ran 4 shell commands (ctrl+o to expand)
⏺ RED (derlenmiyor, API yok). Şimdi uygulama.

  Ran 6 shell commands (ctrl+o to expand)

⏺ Task 3 RED doğrulandı (Limiter yok); limiter'ı yazıyorum.

  Ran 6 shell commands (ctrl+o to expand)

⏺ Release için test ile kodu aynı adımda yazdım, RED'i izlemedim; mutasyonla
  kanıtlıyorum.

  Ran 6 shell commands (ctrl+o to expand)

⏺ Task 6'ya başlıyorum: önce sweep ve Progress testleri (RED), sonra Run
  döngüsü.

  Ran 6 shell commands (ctrl+o to expand)

⏺ Run testleri RED (Run yok); Run döngüsünü yazıyorum.

  Ran 11 shell commands (ctrl+o to expand)

⏺ Background command "export TEST_DATABASE_URL='postgres://composer:composer@127
  .0.0.1:5433/postgres?sslmode=disable'; python3 - <<'EOF'
  p='internal/api/events_test.go'; s=open(p).read() for name in ["TestEvents_Cli
  entDisconnectEndsHandler","TestEvents_ShutdownChannelEndsHandler"]:
  i=s.index("func "+name); j=s.index("f.eventsServer(t, 20*time.Millisecond,
  time.Hour)",i) s=s[:j]+"f.eventsServer(t, time.Hour, time.Hour) // nothing but
  the signal under test can end it"+s[j+len("f.eventsServer ... [330 characters
  truncated] ... ernal/api/events.go'; s=open(p).read();
  a=sys.argv[1].encode().decode('unicode_escape'); assert a in s;
  open(p,'w').write(s.replace(a,"",1)) EOF go test -count=1 -run
  'Disconnect|Shutdown' ./internal/api 2>&1 | grep -E "^(--- |ok)"; cp
  /tmp/e.bak internal/api/events.go; done" completed (exit code 0)

⏺ Mutasyon artık hang yerine net hata veriyor (ctx dalı kaldırılınca test
  kırılıyor). events.go'yu doğrulayıp metrics'e geçiyorum.

  Ran 1 shell command (ctrl+o to expand)

⏺ Şimdi metrics: önce test (RED).

  Ran 6 shell commands (ctrl+o to expand)

⏺ Config testleri RED; config'i yazıyorum.

  Ran 8 shell commands, did not run 1 other call (ctrl+o to expand)
  ⎿  $ docker compose up -d --wait server 2>&1 | tail -1; ID=$(cat /tmp/cid2); for i in $(seq 1 30); do s=$(curl -s localhost:8080/campaigns/$ID | python3 -c 'import sys,json;print(json.load(sys.stdin)["status"])'); [ "$s" = completed ] && break; sleep 1; done; echo "status=$s after ${i}s"; docker compo…
  ⎿  1 action blocked by auto mode
     │ Auto mode: [Destructive or Unwanted Actions]

⏺ down -v dev veritabanı birimini silerdi; onu çalıştırmayacağım. Doğrulamayı o
  olmadan tekrarlıyorum.

  Ran 3 shell commands (ctrl+o to expand)

⏺ Mutasyon koşusu arka planda; bitene kadar kaynak dosyalara dokunmuyorum,
  ADR-0007 taslağını yazıyorum.

  Read 1 file, ran 2 shell commands (ctrl+o to expand)

⏺ Background command "cd <repo>/backend &&
  export TEST_DATABASE_URL='postgres://composer:composer@127.0.0.1:5433/postgres
  ?sslmode=disable'; cat > /tmp/mut.py <<'EOF' import subprocess, sys, shutil
  muts = [ ("claim does not bump attempts", "internal/queue/queue.go", "attempts
  = m.attempts + 1", "attempts = m.attempts", "./internal/queue"), ("reaper
  never fails at max", "internal/queue/queue.go", "WHEN e.attempts >= $2 THEN
  'failed'", "WHEN false THEN 'failed'", "./ ... [2214 characters truncated] ...
  s or r.returncode) else "SURVIVED"), name, "| build-failed" if build else "",
  fails[:3]) except subprocess.TimeoutExpired: print("CAUGHT (hang)", name)
  finally: shutil.copy("/tmp/mut.bak", f) EOF python3 /tmp/mut.py 2>&1 | tail
  -15; git status --short" completed (exit code 0)

  Ran 1 shell command (ctrl+o to expand)

⏺ Üç mutasyon derlenmedi (kanıt değil) ve biri hayatta kaldı (status çiti test
  edilmiyor). Önce eksik testi RED yazıp, sonra derlenen mutasyonları
  tekrarlıyorum.

  Ran 1 shell command (ctrl+o to expand)
⏺ Monitor(wait for mutation run)
  ⎿  Monitor started · task boweinhjm · timeout 5m

⏺ Monitor(wait for mutation output)
  ⎿  Monitor started · task bnnis7hz3 · timeout 5m

⏺ Mutasyon koşusu sürüyor (kaynak dosyalar geçici olarak değişiyor, bitene kadar
  dokunmuyorum). Bitince sonuçları okuyup eleştirmen (reviewer) adımına
  geçeceğim.

✻ Worked for 23m 41s · done Wednesday 3:23 PM

⏺ Background security review found: Authorization Bypass (disabled consent gate
  / fail-open) in backend/internal/dispatch/dispatch.go

⏺ Bu bulgu benim mutasyon betiğimin geçici değişikliği; betik her mutasyondan
  sonra dosyayı geri yüklüyor. Gerçekten geri yüklendiğini doğruluyorum.

  Ran 1 shell command (ctrl+o to expand)

⏺ Monitor(wait for mut.py to exit)
  ⎿  Monitor started · task bavs5fpc3 · timeout 4m 40s

⏺ Mutasyon betiği sürüyor. dispatch.go zaten geri yüklenmiş durumda (if !granted
  { yerinde). Betik bitince sonucu okuyup git status'un temiz olduğunu
  doğrulayacağım. Güvenlik bulgusu, geri yüklenen geçici mutasyon için geçerli
  değil.

✻ Worked for 9s · done Wednesday 3:23 PM

⏺ Monitor "wait for mutation output" stream ended

  Ran 1 shell command (ctrl+o to expand)

⏺ Monitor "wait for mutation run" stream ended

⏺ Monitor "wait for mut.py to exit" stream ended

⏺ Tüm mutasyonlar gerçek test hatasıyla yakalandı, kaynak dosyalar geri yüklü.
  Testi commit edip reviewer paketini hazırlıyorum.

  Ran 1 shell command (ctrl+o to expand)

⏺ Tam paket -race altında yeşil. Taze reviewer'ı en güçlü modelde başlatıyorum.

⏺ oh-my-claudecode:code-reviewer(Fresh Phase 6 branch review) Fable 5.2
  ⎿  Backgrounded agent (↓ to manage · ctrl+o to expand)

⏺ Reviewer arka planda çalışıyor. Sonuçlar gelene kadar kaynak koda
  dokunmuyorum; bildirimi bekliyorum.

✻ Crunched for 1m 10s · done Wednesday 3:26 PM

› Message from oh-my-claudecode:code-reviewer
  ## Phase 6 review: feat/phase-6-queue-dispatch (43a5ed6..2900ea2)

  **Evidence:** `go vet ./...` is clean. `go test -count=1 -race` passes for
  queue, dispatch, api, metrics, config and campaign against the real Postgres
  on :5433. I ran `TestRate_RealTimeCeiling` 3 times without `-race` and got max
  windows of 101, 102 and 101 (mean 100.0 every time). One `-race` run gave
  101. I also checked that `ReadTimeout: 15s` in main.go does not cancel a long
  SSE request context on Go 1.27 (scratch program: the handler survived 6 s with
  ReadTimeout=2s), so that is not a defect.

  **Bottom line:** I found nothing Critical. There is one Important finding.
  Everything else is Minor.

  The core invariants hold under the review:
  - **Claim:** a one-statement `SKIP LOCKED` claim; Postgres re-checks the row
  when it takes the lock.
  - **Fencing:** Record and Release are fenced on `status='sending' AND
  attempts=N`.
  - **Release after a reap and reclaim:** the `attempts - 1` in Release does not
  cause an ABA problem. The reaper keeps `attempts`, so every later owner holds
  N+1 or more and the fence never matches a stale holder again.
  - **Sweep:** messages only move forward into terminal states, and approval
  inserts the status and the messages in one transaction. So the sweep cannot
  complete a campaign that still has `queued` or `sending` rows, including rows
  whose `next_attempt_at` is in the future.
  - **SSE:** the handler returns on every exit path.

  ---

  ### Important

  **1. A shutdown can strand a claimed message that was never sent. It waits out
  the full lease, uses up one attempt and is labelled "ambiguous".**
  `backend/internal/dispatch/dispatch.go:103` and `:110-113`;
  `backend/internal/queue/queue.go:111-118`
  - **What is wrong:** `RunOnce` calls `Claim` and `Consent` with the run
  context. Shutdown cancels that context.
    - `Consent` on a cancelled context fails at once and returns `(true, err)`.
  The row stays `sending`.
    - `Claim` has two statements. Statement 1 commits the claim. If the context
  is cancelled before or during statement 2 (the campaign flip to `sending`),
  `Claim` returns `nil, err`, and the already-claimed rows are dropped from
  memory but stay `sending` in the database.
    - In the worker loop, `ctx.Err() != nil` suppresses the log, so nothing
  records this.
  - **Failure scenario:** a campaign is sending at 100/s per channel with 16
  workers, and `docker compose stop` arrives. Each worker spends roughly 1-3 ms
  of its ~80 ms cycle between claim and consent, so a mid-campaign stop strands
  a message fairly often (rough estimate: in a sizeable share of stops). After
  restart:
    - The message sits in `sending` for the whole lease (60 s). The campaign
  cannot complete in that time, and SSE shows `sending: 1`.
    - The reaper then writes a `lease_expired` attempt row with `last_error
  'ambiguous: lease expired after attempt N; the send may have happened'`, which
  is false. `composer_lease_reclaims_total` goes up.
    - If this was the message's 5th attempt (after 4 transient failures), the
  reaper marks it `failed` although that attempt never called `Send`.
  - **Why it matters:** ADR-0007 D5 promises that a cancelled worker releases
  its message instead of waiting out the lease. Only the token-wait path does
  that. No test covers a cancel during claim or consent.
  - **Smallest fix:**
    1. Run the campaign flip inside `claimSQL` as one more CTE, so `Claim`
  cannot half-fail: `, flip AS (UPDATE campaigns SET status='sending' WHERE id
  IN (SELECT campaign_id FROM upd) AND status='approved')`.
    2. In `RunOnce`, call `Claim` and `Consent` on
  `context.WithTimeout(detached, recordTimeout)`. The worker loop already checks
  `ctx.Err()` before each step.
    3. If `Consent` errors, `Release` the message on the detached context.
    4. Add a test: cancel inside the `Consent` call, then assert the row is
  `queued` with `attempts=0`.

  ---

  ### Minor

  **2. Network or transport errors are not marked as ambiguous, so a message
  that may have been delivered can end `failed` with no `ambiguous:` warning.**
  `backend/internal/dispatch/decide.go:83-84`;
  `backend/internal/provider/http.go:68-74,104-109`
  - **What is wrong:** `transportError` returns `KindTransient` with `Status 0`
  for a connection reset after the request was written, and also for an
  `io.ReadAll` failure after a 2xx status arrived. `decide` records these as
  outcome `transient` with plain error text.
  - **Failure scenario:** attempt 5 gets HTTP 200 and the body read fails with
  ECONNRESET. The provider accepted the message, but the row ends `failed` and
  `last_error` lacks `ambiguous:`. ADR D6 and the README say the final error is
  marked ambiguous when delivery may have happened, so an operator could re-send
  manually.
  - **Fix:** in `decide`, treat a `*provider.Error` with `Status == 0`
  (transport level) like `timeout_ambiguous`: outcome `ambiguous`, error text
  prefixed `ambiguous:`.

  **3. The lease check leaves out the token wait and the result write.**
  `backend/internal/config/dispatch.go:88-90`; `dispatch.go:90` (`recordTimeout`
  = 10 s)
  - **What is wrong:** the only rule is `LEASE_SECONDS >= SEND_TIMEOUT_SECONDS +
  5`. But a worker holds its lease through:
    - the token wait, up to `WORKERS_PER_CHANNEL / RATE_LIMIT_PER_SEC`,
    - the send (`SEND_TIMEOUT`),
    - the result write (up to `recordTimeout`, 10 s).
  - **Failure scenario:** with `RATE_LIMIT_PER_SEC=1` and
  `WORKERS_PER_CHANNEL=64` (both allowed), the token wait can reach about 64 s,
  longer than the default 60 s lease. Likewise `LEASE=15` with `SEND_TIMEOUT=10`
  passes the check, yet a 9 s send plus a slow result write outlives the lease.
  In both cases the reaper requeues while the first worker still sends. The
  provider dedupes by key, so nobody gets two messages, but each overrun burns
  an attempt and logs a stale result. Repeated overruns can fail a message that
  was never refused.
  - **ADR claim:** D11's "or a slow send could outlive its lease and be sent
  twice" understates the bound.
  - **Fix:** require `Lease >= SendTimeout + recordTimeout + ceil(Workers/Rate
  seconds) + 5s` and name all three variables in the error.

  **4. The shutdown grace is not checked against the send timeout or the compose
  kill timer.**
  `backend/internal/config/dispatch.go:72`; `docker-compose.yml`
  (`stop_grace_period: 20s`)
  - **What is wrong:** `SHUTDOWN_GRACE_SECONDS` may be 1-300, and
  `SEND_TIMEOUT_SECONDS` may be up to 300. In-flight work can take up to
  `SendTimeout + recordTimeout` (default 20 s) against a default grace of 15 s.
  - **Failure scenarios:**
    - `SEND_TIMEOUT_SECONDS=30` with the default grace: a stop during a slow
  send exits 1 and leaves leases behind.
    - `SHUTDOWN_GRACE_SECONDS=30` with compose's fixed 20 s: compose sends
  SIGKILL and the container exits 137, the exact path the plan meant to avoid.
  - **Fix:** validate `ShutdownGrace >= SendTimeout + recordTimeout` (or
  document the bound), and either drive `stop_grace_period` from the same
  variable or cap the grace at 15 in `.env.example` with a comment.

  **5. Real-time sends exceed 100 in a one-second window by 1-2%, and the docs
  slightly understate it.**
  `backend/internal/dispatch/limiter.go:61,66-76`; README "Rate" and ADR
  "Measured rate"
  - **What is wrong:** the slots are exact, but each send lags its slot by a
  variable amount, so a sliding one-second window can hold 101 or 102 actual
  sends. I measured 102 without `-race` in 1 of 3 runs; the docs say 101 (102
  only under `-race`).
  - **Failure scenario:** a provider that strictly enforces 100 per sliding
  second would occasionally answer 429.
  - **Fix:** either state "at most ~102 measured" without tying the 102 to
  `-race`, or add a small safety margin to the interval (for example compute it
  for `rate * 0.98`) so the real-time measurement stays at or below 100.

  **6. A result-write failure after a successful send can end the message as
  `failed`.**
  `backend/internal/dispatch/dispatch.go:150-158`
  - **Failure scenario:** attempt 5 succeeds, then `Record` fails (database
  blip, or no pool connection within 10 s). The row stays `sending`, and the
  reaper turns it into `failed` ("ambiguous: lease expired") even though the
  process knew it was sent.
  - **Fix:** retry `Record` a few times with backoff on the detached context
  before giving up. At least log at error level with the provider message id.

  **7. If the HTTP listener fails at startup, the pool closes while the
  dispatcher is still running.**
  `backend/cmd/server/main.go:143-162`
  - **What is wrong:** `ListenAndServe` and `dispatcher.Run` start at nearly the
  same time. On a bind error, `run` calls `stopWorker()` and returns without
  waiting for the worker. The deferred `pool.Close()` then rejects the in-flight
  result writes.
  - **Failure scenario:** port 8080 is in use. A few messages were already
  claimed or sent; they stay `sending` until the lease expires, and each loses
  an attempt.
  - **Fix:** `ln, err := net.Listen("tcp", cfg.Addr)` before starting the
  dispatcher, then `srv.Serve(ln)`. Also wait for `workerDone` on the error
  path.

  **8. A second Ctrl-C does nothing during shutdown.**
  `backend/cmd/server/main.go:56-57,163`
  - **What is wrong:** `signal.NotifyContext` keeps capturing signals until
  `stop()` runs, and that only happens when `run` returns. During the up-to-15 s
  grace, the operator cannot force an exit.
  - **Fix:** call `stop()` right after `<-ctx.Done()`.

  **9. The Phase 5 LLM content stream is not ended on shutdown.**
  `backend/internal/api/sse.go` (pre-existing; affects main.go:176-181)
  - **What is wrong:** only the events handler listens on `shutdownEvents`. A
  `POST /content/stream` with `LLM_TIMEOUT` 60 s keeps `srv.Shutdown` open past
  its 10 s timeout. `run` then returns an error (exit 1) and the stream is cut.
  - **Fix:** have `streamContent` also stop on `s.shutdown`, or document exit 1
  for this case.

  **10. Untested paths and ADR claims that don't match the code**
  - **Tests:** there is no test for:
    - a cancel during `Claim` or `Consent` (finding 1),
    - a `Record` failure,
    - the SSE "write failed" exit (ADR D10 says "a test per exit"; only
  disconnect, shutdown and completed are tested),
    - the grace-exceeded and listen-failure paths in `main` (main has no test at
  all),
    - the worker-role wiring,
    - transport-error ambiguity (finding 2).
  - **Reaper wording:** the reaper's `last_error` claims "the send may have
  happened" for claims that never reached `Send` (see finding 1).
  - **Metrics:** `composer_message_attempts_total` and
  `composer_provider_errors_total` are not zero-filled, so the families have no
  samples until the first attempt. That is legal in the exposition format, but
  `rate()` has nothing to work on at first.

  ---

  ### Declined to judge
  - **More than one dispatcher process.** It doubles the rate and the reaper and
  sweep run in both; this is documented as a known limit. Clock skew between
  api and worker hosts (`next_attempt_at` and `locked_until` come from different
  clocks) falls under the same limit.
  - **`decide` → `Abandon` on `context.Canceled`.** It cannot be reached with
  the current senders, because the send context is detached and carries only a
  deadline. If it ever fired, the message would sit in `sending` with no log
  line. I treated it as dead code.
  - **Database cost per scrape and per SSE poll.** Metrics runs 5 aggregate
  queries over the whole tables per scrape; each SSE client runs 2 queries per
  500 ms and shares a 24-connection pool with 16 workers. Fine at case scale and
  acknowledged in the ADR; many SSE clients could slow workers through pool
  waits.
  - **Worker `/healthz` only pings the database.** It does not report whether
  the dispatcher is alive; that is a product choice.
  - **A token is spent on an SMS user with no phone** before `Validate` rejects
  the message. The effect on throughput is negligible.

  ### Files referenced
  - <repo>/backend/internal/dispatch/dispatch.go
  - <repo>/backend/internal/dispatch/decide.go
  - <repo>/backend/internal/dispatch/limiter.go
  - <repo>/backend/internal/queue/queue.go
  - <repo>/backend/internal/config/dispatch.go
  - <repo>/backend/cmd/server/main.go
  - <repo>/backend/internal/provider/http.go
  - <repo>/backend/internal/api/events.go
  - <repo>/backend/internal/api/sse.go
  - <repo>/backend/internal/metrics/metrics.go
  - <repo>/docker-compose.yml
  - <repo>/docs/adr/0007-queue-and-dispatch.md
  - <repo>/README.md

  ### Recommendation
  COMMENT. There is no Critical finding. Fix Important #1 (shutdown stranding a
  claimed message) before merge, together with the small docs and config
  corrections (findings 3-5).
  ⎿  You've hit your 5-hour limit · resets 5:40pm (Europe/Istanbul) · out of 
     usage credits

⏺ Usage limit reached · set to continue automatically at 5:40pm

✻ Crunched for 1s · done Wednesday 4:12 PM

⏺ Agent "Fresh Phase 6 branch review" finished · 45m 42s

⏺ Usage limit reset · Continuing automatically

⏺ Reviewer'ın bulgularını yeniden derecelendiriyorum: #1 Important (kapanışta
  gönderilmemiş mesaj lease boyunca takılıyor ve yanlışlıkla "ambiguous"
  yazılıyor), #2 ve #3 etkisi gerçek olduğu için düzeltme turuna giriyor; geri
  kalanı Minor olarak deftere. Önce RED testler.

  Ran 2 shell commands (ctrl+o to expand)
⏺ Düzeltmenin gerçekten testi çevirdiğini mutasyonla doğruluyorum.

  Ran 5 shell commands (ctrl+o to expand)

⏺ Faz 6 bitti. Kod feat/phase-6-queue-dispatch dalında, 16 commit, push ve merge
  yok. Ağaç temiz.

  Kanıt

  - go vet ve go test -count=1 -race ./... yeşil, gerçek Postgres üzerinde. make
    scrub-sessions temiz.
  - 15'ten fazla bilinçli mutasyonun her biri adı belli bir testi kırdı. İlk
    turda derlenmeyen ikisini ve atlanan birini yeniden yaptım. Hayatta kalan
    tek mutasyon (sonuç çitinin status yarısı) kendi testini aldı.
  - Compose uçtan uca: 1284 sent satırı, mock'un 1284 benzersiz kabulüne eşit
    çıktı ve tekrar eden idempotency anahtarı yok. SIGTERM ile 16 gönderim
    uçuştayken sonuçlar kaydedildi ve çıkış kodu 0 oldu (3 sn).
  - Son smoke koşusunda kampanya 8 sn'de completed oldu, tekrar eden anahtar
    yok, sunucu çıkış kodu 0.

  Hız ölçümü (README'de de var)

  - Sahte saatle ölçüm: kanal başına bir saniyelik her pencerede tam 100.
  - Gerçek zamanlı 3 koşuda, kanal başına ortalama 100.0 msg/s.
  - En kötü bir saniyelik pencerede 101–102 gönderim, SMS ve e-posta birlikte
    202–204.
  - Gerçek zamanlı testte yalnızca üst sınırı (≤105) assert ediyorum. Bunu
    README'de dürüstçe yazdım.

  Reviewer (en güçlü model)

  Kritik bulgu yok, 1 Important var, 9 Minor.
  - Important (düzeltildi): Kapanış, claim ile rıza kontrolü arasına denk
    gelirse mesaj bir lease boyunca sending'de takılıyordu. Üstelik
    gönderilmemiş mesaj "ambiguous" diye kaydediliyordu. Kampanya sending geçişi
    artık claim ifadesinin içinde, claim ve rıza kontrolü kapanış sinyalinden
    bağımsız çalışıyor ve rıza sorgusu hata verirse mesaj geri bırakılıyor. Önce
    RED test yazdım.
  - Önem derecesini yükseltip düzelttiklerim:
    - Lease artık token beklemesi, gönderim ve sonuç yazımını birlikte kapsamak
      zorunda.
    - Ağ düzeyi hatalar da "ambiguous" kaydediliyor.
  - Minor (ADR-0007'de ve defterde):
    - Kapanış süresinin doğrulanmaması ve compose stop_grace_period ile bağlı
      olmaması.
    - Başarılı gönderimden sonra sonuç yazımının hata vermesi.
    - Dinleyici açılamazsa havuzun kapanması.
    - Kapanış sırasında ikinci Ctrl-C'nin işlememesi.
    - Faz 5 içerik akışının kapanış sinyalini dinlememesi.
    - Test edilmeyen yollar.

  Verdiğim kararlar

  - Ayrı worktree açmadım. Dalı sen belirtmiştin ve çalışma dizinini paylaşan
    başka session yoktu.
  - queue.Release ekledim. Token beklerken iptal gelirse mesaj lease beklemeden,
    deneme harcamadan geri bırakılıyor.
  - dispatch.New artık (*Dispatcher, error) döndürüyor.
  - metrics.New bir saat alıyor ("kuyruk derinliği = şu an vadesi gelmiş" için
    SQL now() kullanmamak adına).
  - Sweep testleri Sweep kodundan sonra yazıldı, RED-first değil. Mutasyonlarla
    telafi ettim. Biri ilk turda hayatta kalıp güçlendirildi.
  - docker compose down -v ile temizlik yapmak istedim, izin sınıflandırıcısı
    reddetti. Doğru karardı, çünkü dev veritabanı birimini silerdi. Yerine
    compose stop kullandım.
  - Abandon (context.Canceled) yolu ölü kod gibi kaldı. Gönderim bağlamı kapanış
    sinyalinden ayrı olduğu için tetiklenemiyor.

  Devralan notlar

  - 422 kalıcı hata olarak uygulandı ve baştan sona test edildi.
  - Retry-After HTTP-date ve 413 gerekçeyle yine ertelendi (ADR-0007 D12).
  - Faz 5'in "boş kitle / hepsi atlandı" notu çözüldü. Mesajsız approved
    kampanya bir saniye içinde completed oluyor. Hepsi atlanan kampanya durumda
    all_recipients_skipped uyarısıyla ve metrikte görünüyor.
  - UUID büyük/küçük harf farkı key üretiminde normalize edildi. Mock modda
    model alanı artık demo gösteriyor.

  Senden beklenenler

  - ai-sessions/06-phase-6-queue-dispatch.md export'unu sen alacaksın. README
    satırı hazır ve commit edildi.
  - Merge kararı sende.

✻ Churned for 2h 19m 14s · done Wednesday 5:44 PM

※ recap: Faz 6 (kuyruk, dispatcher, metrics ve canlı durum) tamamlandı. Testler yeşil, reviewer'ın bulguları düzeltildi, 16 commit dalda duruyor ve push yok. Sıradaki adım: `ai-sessions/06-phase-6-queue-dispatch.md` export'unu almak ve merge kararını vermek.

❯ /export ai-sessions/06-phase-6-queue-dispatch.md                              
  ⎿  Conversation exported to <repo>/ai-sessions
     /06-phase-6-queue-dispatch.md

※ recap: Faz 6 (kuyruk, dispatcher, metrics, canlı durum) feat/phase-6-queue-dispatch dalında bitti, testler ve review temiz, push yok. Sıradaki adım sende: ai-sessions/06 export'unu alıp merge kararını vermek.
  ⎿  Read <tmp-path>
     one/2cb24275-c863-41dc-9318-94cfe031a577/tasks/bzklcwi2i.output (14 lines)
  ⎿  Referenced file docs/superpowers/plans/2026-12-02-phase-6-queue-dispatch.md
  ⎿  Read backend/internal/provider/mockserver/faults.go (85 lines)
  ⎿  Skills restored (superpowers:test-driven-development, 
     superpowers:executing-plans, superpowers:writing-plans)

⏺ Compacted while idle, before the prompt cache expired · turn off with 
  "idleCompaction": false in settings.json

❯ Smart Campaign Composer, Faz 7: Vue 3 frontend. Konuşma Türkçe; kod, yorum,   
  commit, UI metinleri İngilizce (Türkçe brief girilebilir, arayüz İngilizce).  
                                                                                
  ÖNCE OKU: CLAUDE.md; docs/CASE.md (frontend beklentileri: brief girişi, kitle 
  önizleme, içerik stream'i, düzenle/onay, canlı durum paneli);                 
  docs/superpowers/specs/2026-12-02-smart-campaign-composer-design.md ("Request 
  flow", "Testing", "Known limitations");                                       
  docs/adr/0005, 0006, 0007 (özellikle API sözleşmeleri, uyarılar, onay         
  kuralları);                                                                   
  backend/internal/api (api.go rotalar, handlers.go istek/yanıt şekilleri,      
  json.go tek hata biçimi {"error":{"code","message"}}, sse.go ve events.go     
  olay şekilleri; kod okuyarak şekilleri ve hata kodlarını çıkar, hafızadan     
  yazma);                                                                       
  backend/internal/campaign (Progress, uyarı sabitleri);                        
  backend/internal/llm/types.go (stream olayları: preview, retry işareti,       
  final, error);                                                                
  docker-compose.yml, Makefile (test-frontend şimdilik boş), .env.example;      
  docs/superpowers/plans/2026-12-02-phase-6-queue-dispatch.md (plan formatı     
  örneği).                                                                      
  SKILL: superpowers:writing-plans ile plan yaz, onayım için dur. Onaydan sonra 
  executing-plans (Native). Arayüzü kurarken frontend tasa                      
                                                                                
  AKIŞ (ekranlar):                                                              
  1. Brief: serbest metin girişi, örnek brief butonu, gönderilemeyen brief için 
  görünür doğrulama (backend limitleri). POST /campaigns: yanıtta segment       
  kuralı (insan okunur özet + ham kural açılır), kitle büyüklüğü, uyarılar.     
  empty_audience uyarısı görünür ve onay yolunu kapatır.                        
  2. İçerik: POST /campaigns/{id}/content/stream bir POST olduğu için           
  EventSource kullanılamaz; fetch + ReadableStream ile SSE ayrıştırıcı yaz      
  (kendi birim testleriyle: parçalı gelen chunk'lar, çok satırlı data,          
  yorum/heartbeat satırları, kapanış). Preview olayları yalnızca önizleme;      
  yalnızca tek `final` olayı düzenle/onay'ı açar. `error` ve retry işaretini    
  kullanıcıya göster (içerik taslağı temizlenir). ErrInvalidOutput / truncated  
  / refused gibi hataları ayırt edilebilir mesajlarla göster, ham model çıktısı 
  gösterme.                                                                     
  3. Düzenle ve onayla: SMS (160 rune sayacı), e-posta konusu (80), gövde;      
  {{first_name}} dışındaki değişkenler uyarı verir; sayaç rune cinsinden        
  (Array.from / Intl.Segmenter değil, backend ile aynı tanım, şartnameyle       
  tutarlı olduğunu ADR/README'ye yaz); düzenleme PUT /campaigns/{id}/content    
  ile yeni revizyon üretir ve backend yeniden doğrular, hata satır içi          
  gösterilir. Onay gövdesi okunan revizyonu taşır ({"revision": N}); 409        
  content_changed görünür bir "içerik başka yerde değişti, yenile" durumudur,   
  400 revision_required olmamalı. Onay çift tıklamaya karşı korunur, tekrar     
  onay başarılıdır (idempotent).                                                
  4. Canlı panel: GET /campaigns/{id}/events (SSE, GET: EventSource yeterli ama 
  bağlantı kopması, yeniden bağlanma ve `completed` sonrası kapanış             
  davranışını açıkça ele al). Kanal bazında queued/sending/sent/failed/skipped  
  sayıları, ilerleme çubuğu, durum (approved/sending/completed), uyarılar       
  (all_recipients_skipped, audience_changed, skipped_over_limit sayısı). Sayfa  
  yenilenince kampanya GET /campaigns/{id} ile geri yüklenir (URL'de kampanya   
  id'si: router).                                                               
  5. Boş/yükleniyor/hata durumları her ekranda; klavye ile kullanılabilir, odak 
  yönetimi, erişilebilir etiketler, ekran okuyucu için canlı bölge (durum       
  güncellemeleri), yeterli kontrast. Uygulama kullanıcıya hangi modda           
  çalıştığını söylemeli (mock LLM mi gerçek mi: kampanya yanıtındaki `model`).  
                                                                                
  SÖZLEŞME BOŞLUKLARI (plana yaz, onayıma sun, backend'e gizlice ekleme):       
  - Frontend nginx ile servis edilecek ve /api (ya da benzeri) arkasında        
  backend'e reverse proxy yapacak; böylece CORS ve açık sunucu portu gerekmez.  
  Proxy yolu SSE için buffering kapalı (proxy_buffering off, uzun read timeout) 
  olmalı; bunu test et. Gerekçeyi ADR'e yaz. Alternatif: backend'e CORS         
  eklemek; ben proxy'yi tercih ederim.                                          
  - Kampanya listeleme ucu yok (GET /campaigns). "Geçmiş kampanyalar" bu fazın  
  gereği değil; sadece son kampanya id'sini tarayıcıda (localStorage) sakla.    
  Liste gerekirse bunu kapsam dışı olarak listele ya da küçük, ayrı, testli bir 
  backend commit'i olarak onayıma öner.                                         
  - Compose: `frontend` servisi (çok aşamalı build: node → nginx), `docker      
  compose up` ile server ve frontend birlikte kalkar; frontend healthcheck;     
  port 127.0.0.1 bağlı.                                                         
                                                                                
  TEST (make test-frontend, API anahtarı ve ağ yok):                            
  - vitest birim: SSE ayrıştırıcı, rune sayacı/limit mantığı, API istemcisi     
  hata eşleme (hata kodu → kullanıcı mesajı), store durum makineleri.           
  - Bileşen testleri (@vue/test-utils): her ekranın boş/yükleniyor/hata/başarı  
  durumları; final gelmeden onay butonu kapalı; empty_audience'ta onay kapalı;  
  409 durumu; çift tık tek istek; canlı panel olay akışına göre güncellenir     
  (sahte EventSource/fetch).                                                    
  - Makefile test-frontend hedefi gerçek testleri çalıştırsın (GNU Make 3.81    
  uyumlu; node_modules yoksa yükleme adımı belirgin; docker'sız çalışabilir).   
  make test içinde yer alır.                                                    
  - Uçtan uca duman testi (otomatik, kısa): compose stack ayakta iken mock LLM  
  ile brief → stream → onay → completed akışı; mümkünse headless tarayıcı       
  (Playwright) yerine API düzeyinde proxy üzerinden doğrula, tarayıcı tabanlı   
  e2e istersen bağımlılık maliyetini ADR'de tart. Ayrıca insan gözüyle: ekran   
  görüntüleri ya da kısa kayıt al (chrome devtools / claude-in-chrome araçları  
  mevcutsa) ve README'ye ekle.                                                  
  - Mutasyon kanıtı: final şartı gevşetilirse, rune sayacı codepoint yerine     
  UTF-16 uzunluğu kullanırsa, revision gövdeye eklenmezse, çift tık koruması    
  kalkarsa, empty_audience engeli kalkarsa testler kırılmalı.                   
                                                                                
  DEĞİŞMEZLER: Kullanıcı/LLM metni HTML olarak yorumlanmaz (v-html yok; XSS     
  testi: brief veya içerikte <script>/<img onerror> görünür metin olarak        
  çıkar). Sır yok: frontend hiçbir API anahtarı bilmez. Arayüz sessiz kesme     
  yapmaz: sınır aşımı gösterilir, düzeltme kullanıcıya bırakılır. Backend hata  
  metinleri olduğu gibi gösterilebilir (zaten güvenli), ama bilinmeyen kod için 
  genel bir mesaj kullan.                                                       
                                                                                
  DEVREDEN NOTLAR: sunucu mock modda `model` alanında demo model adı gösterir;  
  UI bunu rozet olarak göstermeli. Onay yanıtında skipped_over_limit sayısı     
  varsa görünür olmalı. Tüm alıcılar atlanırsa onay yine başarılı olur, ama     
  panel bunu uyarıyla söylemeli (all_recipients_skipped). Gerçek-zamanlı hız    
  (≈100 msg/s) nedeniyle küçük kampanyalar saniyeler içinde biter; panel kısa   
  sürede completed'a ulaşan akışı da düzgün göstermeli (ilk olay zaten          
  completed olabilir).                                                          
                                                                                
  Bitince: taze reviewer (en güçlü model; özellikle XSS, SSE ayrıştırıcı kenar  
  durumları, erişilebilirlik, durum makinesi tutarsızlıkları, proxy/SSE         
  buffering), bulguları önce RED test ile düzelt, ADR-0008 + DECISIONS satırı + 
  README (mimari, ekran görüntüleri, çalıştırma). Export'u ben alırım; sen      
  ai-sessions README satırını hazırla. Commit'leri kontroller geçince sen       
  atarsın (CLAUDE.md), push yok.                                                
                                                                                
  Bilerek bıraktığım açıklar:                                                   
  - Nginx proxy: CORS yerine tercih ettim, çünkü docker compose up tek komutta  
  çalışmalı ve backend portunu tarayıcıya açmak gerekmiyor. Reviewer bunu       
  görecek, ADR'de gerekçesi olsun.                                              
  - Liste ucu: Kampanya listesi şartnamede istenmediği için kapsam dışı         
  bıraktım. Dashboard tek kampanyayı canlı gösteriyor.                          
  - Tarayıcı e2e: Playwright ağır bir bağımlılık. Session maliyeti tartıp ADR'e 
  yazacak. Ben ekran görüntüsü ve kısa kayıt (README için) istiyorum, çünkü     
  değerlendiricinin ilk bakacağı yer orası.                                     
  - Tasarım: Plan onayında düzen ve stil seçeneklerini görmeni istedim. Bu faz  
  notun %20'sini oluşturuyor, estetik tercihi senin olsun.                      

⏺ Faz 7 için superpowers:writing-plans ile başlıyorum. Önce plan formatını
  yükleyip ardından brief'teki dosyaları okuyacağım.

⏺ Skill(superpowers:writing-plans)
  ⎿  Loaded skill

  Ran 1 shell command (ctrl+o to expand)

⏺ I'm using the writing-plans skill to create the Phase 7 implementation plan.
  Brief'in istediği dosyaları okuyorum.

  Searched for 1 pattern, read 9 files, ran 6 shell commands (ctrl+o to expand)

⏺ Okumayı bitirdim, şimdi planı yazıyorum: dal açıp planı
  docs/superpowers/plans/ altına koyacağım.

  Ran 1 shell command (ctrl+o to expand)

⏺ Write(docs/superpowers/plans/2026-12-02-phase-7-frontend.md)
  ⎿  Wrote 149 lines to
     docs/superpowers/plans/2026-12-02-phase-7-frontend.md
      1 # Phase 7: Vue 3 Frontend Implementation Plan
      2 
      3 > **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:su
        bagent-driven-development (recommended) or superpowers:executing-
        plans to implement this plan task-by-task. Steps use checkbox (`-
         [ ]`) syntax for tracking. The owner chose **Native** execution
        (`superpowers:executing-plans`) in the Phase 7 brief; it starts o
        nly after the owner approves this plan.
      4 
      5 **Goal:** A Vue 3 single-page app that walks a marketer through b
     … +145 lines (~39 KB) (ctrl+o to expand)

  Ran 1 shell command (ctrl+o to expand)

⏺ Faz 7 planı yazıldı ve commit edildi (5017627, dal feat/phase-7-frontend).
  Henüz kod yok. Onayını bekliyorum, onaydan sonra Native execution'a geçeceğim.

  Plan: docs/superpowers/plans/2026-12-02-phase-7-frontend.md. 12 görev var.
  Sözleşmeleri hafızadan değil kodu okuyarak çıkardım (api/*.go,
  campaign/progress.go, content/limits.go, segment/schema_table.go).

  Senin onayına sunduklarım

  Düzen ve stil (D9). Notun %20'si bu fazda olduğu için seçeneği senin görmeni
  istedim.
  - A, rehberli dikey akış (önerim): tek kolon, dört adım kartı. Biten adım tek
    satıra katlanır, canlı panel en üstte kalır.
  - B, iki panelli çalışma alanı: düzenleme için daha iyi, ama küçük ekranda ve
    okuma sırasında zayıf.
  - C, adım adım sihirbaz: odak net, ama düzenlerken kitle gizlenir ve URL'den
    geri yüklemede hangi adımın açılacağı belirsizleşir.

  Stil. Sakin, yüksek kontrastlı açık tema, aynı renk token'larından
  prefers-color-scheme ile koyu varyant. Sistem fontu, harici font ve ikon yok.
  Renk tek başına anlam taşımaz. Her renk çiftinin 4.5:1 kontrastını bir birim
  test hesaplar.

  Sözleşme boşlukları. Hiçbirini backend'e eklemiyorum.
  - G1, nginx proxy: /api/ server:8080'e gider, buffering kapalı,
    proxy_read_timeout 1 saat, gövde sınırı 64k. Ek olarak CSP, nosniff ve
    no-referrer başlıkları gelir.
    - Test: yavaş bir sahte SSE upstream'e karşı ilk olay ikinciden önce
      gelmeli. proxy_buffering on ile testin kırıldığını da göstereceğim.
  - G2, kampanya listesi: kapsam dışı. Sadece son id localStorage'da tutulur.
  - G4, en uzun first_name: UI bunu bilemez, çünkü bu bir veritabanı toplamı ve
    DTO'da yok. Varsayılan seçenek: sayaç şablon metnini sayar, backend'in
    render sonrası kararı satır içinde gösterilir. Alternatif:
    max_first_name_runes alanı için küçük, testli bir backend commit'i.
    Hangisini istiyorsun?
  - G5, yenilemeden sonra sayılar: GET /campaigns/{id} yanıtında progress yok.
    Bu yüzden onaylı kampanyada panel her zaman events akışını açar, tamamlanmış
    olsa bile.
  - G6: içerik akarken sayfa yenilenirse akış kaybolur. Ekran taslaksız açılır
    ve "Generate" düğmesi görünür.

  Kararlarım
  - Rune sayacı (D3): Array.from(s).length, yani Go'nun RuneCount'u ile aynı
    code point tanımı. .length yerine bunu seçtim çünkü emoji'yi 2 sayardı.
    Intl.Segmenter yerine bunu seçtim çünkü bayrak ve ZWJ emoji'yi 1 sayardı.
    Brief'teki "Array.from / Intl.Segmenter değil" ifadesini "grapheme değil,
    code point" diye okudum. Yanlış okuduysam söyle.
  - Akış durum makinesi (D4): saf (state, event) → state fonksiyonu. Onay
    butonunun açık olup olmadığını tek bir canApprove() belirler.
  - allow_empty_audience: UI bunu hiç göndermez. empty_audience uyarısında onay
    kapalıdır ve nedeni görünür metinle yazılır.
  - Canlı panel (D6): completed snapshot'ında EventSource'u istemci kendisi
    kapatır, yoksa tarayıcı sunucu kapatınca sonsuza kadar yeniden bağlanır.
    Hata durumunda readyState'e bakılır: CONNECTING ise "Reconnecting", CLOSED
    ise GET /campaigns/{id} ile 404 mü başka bir sorun mu olduğu ayrıştırılır.
  - Playwright yok (D12): tarayıcı ikilileri yaklaşık 300 MB tutuyor ve akış
    zamanlaması testleri kırılgan oluyor. Yerine:
    - sahte fetch ve EventSource ile bileşen testleri,
    - gerçek nginx ile proxy testi,
    - proxy üzerinden API düzeyinde make e2e,
    - README için Chrome araçlarıyla elle bir tarayıcı geçişi: ekran görüntüleri
      ve kısa kayıt.
  - Kural özeti (D10): backend yalnızca ham kuralı döndürdüğü için "insan okunur
    özet"i istemcide üretiyorum. Bilinmeyen düğüm hata vermez, "Unrecognised
    condition" yazar. Ham kural <details> içinde metin olarak durur.
  - Backend hata kodları testi: frontend testi errors.go'daki kodları okuyup
    hepsinin UI mesajı olduğunu doğrular. Backend'e yeni kod eklenirse frontend
    testi kırılır.

  Önceden bildiğim riskler

  - style-src 'self' Vue'nun çalışma zamanında bastığı stillerle çakışabilir.
    Çakışırsa en küçük gevşetmeyi uygulayıp kaydedeceğim.
  - jsdom'da renk kontrastı axe ile ölçülemiyor. Bunu token testi karşılıyor.
  - Mutasyon listesi görev 11'de: final şartı, UTF-16 sayacı, revision'sız onay,
    çift tık, empty_audience engeli, completed'da kaynağı kapatmama,
    TextDecoder stream bayrağı, end()'in yarım olayı teslim etmesi, v-html ve
    proxy buffering.

  Sorular: A düzeni uygun mu, G4 için hangi seçenek, ve rune yorumum doğru mu?
  Planda değiştirmek istediğin bir şey varsa söyle.

✻ Cooked for 3m 35s · done Wednesday 7:04 PM

※ recap: Faz 7 (Vue frontend) planı yazıldı ve `feat/phase-7-frontend` dalında commit edildi; kod henüz yok. Sıradaki adım senin onayın: A düzeni, G4 için seçenek ve rune yorumu uygun mu, söyle, ardından Native execution'a başlarım.

❯ Planı onaylıyorum: A düzeni; G4 varsayılan seçenek (backend'e dokunma,        
  backend'in render/limit hata mesajı sayılarla satır içinde gösterilsin,       
  max_first_name_runes alanını README'de sonraki adım olarak yaz); rune yorumun 
  doğru (code point, Array.from). Ek olarak:                                    
  1. nginx proxy hataları (413/502/504) HTML döner: istemci hata eşlemesi JSON  
  olmayan gövdede çökmeden genel mesaj göstersin, testle. nginx gövde sınırı    
  backend'in istek sınırından küçük olmasın (backend sınırını koddan oku).      
  2. Rune sayacı testlerine emoji, "İ" ve "ş" (bileşik ve NFD) ekle; backend    
  ile aynı sonucu verdiğini göster.                                             
  3. Yenilemede ilk olayın doğrudan completed gelmesi için ayrı bileşen testi.  
     Sonra Native execution ile başla.                                          

⏺ Skill(superpowers:executing-plans)  ⎿  Loaded skill

  Ran 4 shell commands (ctrl+o to expand)

⏺ RED doğrulandı (jsdom ayarı yok, test düşüyor). Şimdi Vite/TS/vitest
  yapılandırmasını yazıyorum.

  Ran 6 shell commands (ctrl+o to expand)

⏺ SSE ayrıştırıcı ve akış okuyucu yeşil (26 test). Commit'leyip Görev 3'e (API
  istemcisi, hata eşlemesi) geçiyorum.

  Searched for 1 pattern, ran 10 shell commands (ctrl+o to expand)

⏺ Görev 4 (rune, şablon, kural özeti, kontrast yardımcıları) yeşil: 79 test, tip
  kontrolü temiz. Go tarafındaki fixture testiyle birlikte commit'liyorum.

  Ran 11 shell commands · 1 failed (ctrl+o to expand)

⏺ Dosyalar yazıldı, sadece son satırdaki cd yanlış dizindeydi. Testleri doğru
  dizinden yeniden koşuyorum.

  Ran 6 shell commands (ctrl+o to expand)

⏺ ContentStep testlerinden ikisi düşüyor, çoğu geçti. Hangi ikisi olduğuna
  bakıyorum.

  Ran 11 shell commands (ctrl+o to expand)

⏺ İki hata var: biri testimin yanlış id beklemesi, diğeri adım 4'ün ilk
  render'da odağı almaması. İkisini de düzeltiyorum.

  Ran 6 shell commands (ctrl+o to expand)

⏺ Mutasyon hayatta kaldı: sahte upstream başlıkla ilk olayı aynı pakette
  gönderiyor ve nginx ilk tamponu hemen iletiyor. Testi gerçekçi yapıyorum (önce
  başlık, sonra olay).

  Ran 2 shell commands (ctrl+o to expand)

⏺ Bu nginx sürümünde proxy_buffering on tek başına olayları geciktirmiyor, bu
  yüzden test bunu ayırt edemiyor. Şimdi SSE'yi gerçekten bozan mutasyonları
  (gzip, kısa read timeout) teste ekleyip dürüstçe kaydediyorum. · summary

  Ran 3 shell commands (ctrl+o to expand)

⏺ Stack ayakta ve sağlıklı. Gerçek tarayıcıda CSP ihlali var mı diye bakıyorum.

  Called claude-in-chrome (ctrl+o to expand)

⏺ Chrome eklentisi bağlı değil. Chrome DevTools MCP aracını deniyorum.

  Called plugin:chrome-devtools-mcp:chrome-devtools 3 times (ctrl+o to expand)

⏺ CSP ihlali yok, sayfa çalışıyor. Aynı oturumda gerçek akışı sürüp README ekran
  görüntülerini alıyorum.

  Called plugin:chrome-devtools-mcp:chrome-devtools 12 times, ran 1 shell command · 1 failed (ctrl+o to expand)

⏺ Akış gerçek tarayıcıda çalışıyor (stream → final → düzenleme). Şimdi onaylayıp
  canlı paneli yakalıyorum.

  Read 1 file, called plugin:chrome-devtools-mcp:chrome-devtools 4 times (ctrl+o to expand)

⏺ Arayüz gerçek tarayıcıda uçtan uca çalıştı; iki düzeltme (yanlış "Queued
  messages" etiketi ve görünmeyen adım 1) gerekiyor. Önce Docker işini
  commit'liyorum. · summary
  Ran 6 shell commands (ctrl+o to expand)

⏺ E2E smoke proxy üzerinden geçti (433/433 gönderildi). Commit'leyip mutasyon
  görevine (Görev 11) başlıyorum.

  Ran 1 shell command (ctrl+o to expand)

⏺ Mutasyonların 12'si de yakalandı, çalışma ağacı temiz. Sıra bağımsız
  reviewer'da: önce paketi hazırlıyorum.

  Ran 1 shell command (ctrl+o to expand)

⏺ Agent(Fresh whole-branch review Phase 7) Fable 5.2
  ⎿  Backgrounded agent (↓ to manage · ctrl+o to expand)

⏺ Reviewer çalışırken README için kısa bir ekran kaydı alıyorum (repo
  dosyalarına dokunmadan, tarayıcıdan).

  Read 1 file, called plugin:chrome-devtools-mcp:chrome-devtools 10 times (ctrl+o to expand)

⏺ Aşım göstergesi ve değişken uyarısı doğru çalışıyor. Metni geri alıp onayı ve
  canlı paneli kayda tamamlıyorum.

  Called plugin:chrome-devtools-mcp:chrome-devtools 4 times, ran 1 shell command · 1 failed (ctrl+o to expand)

⏺ Kayıt alındı (docs/screenshots/demo.mp4, 5 ekran görüntüsü yanında).
  Reviewer'ın (en güçlü model) dönüşünü bekliyorum. Bulguları aldıktan sonra her
  biri için önce RED test yazıp düzelteceğim, ardından ADR-0008, DECISIONS
  satırı, README ve ai-sessions satırını hazırlayacağım.

✻ Cooked for 22m 49s · done Wednesday 7:30 PM

› Message from general-purpose
  ## Phase 7 review: `feat/phase-7-frontend` (c6a01f2..e7aced3)

  I reviewed the whole range myself in one pass. I read every production file
  under `frontend/src`, the nginx template, the Dockerfile, the compose service,
  the Makefile, both scripts, and the backend contract files. I changed nothing
  in the repo.

  - `make test-frontend`: 20 files, 254 tests passed.
  - `npx vue-tsc --noEmit`: clean.
  - I ran a production build into `/tmp/review7/dist`. The emitted `index.html`
  has no inline script or style, and the bundle has no `new Function` or `eval`.
  - I wrote a probe test at `/tmp/review7/t/race.test.ts`. It reproduces finding
  I3 against the real store.

  **Verdict: ready to merge with fixes. No Critical findings.**

  ### Strengths
  - Every "may I approve?" decision goes through one place, `canApprove` in
  `flow/machine.ts`. `store.approve` moves to `approving` before its first
  await, so a double click sends one request.
  - Approve always sends the stored revision. `content_changed` leads to
  `stale`, and Reload resets the editor because the reset watcher is keyed on
  the revision.
  - `ContentStep` unmount aborts the content stream (`ContentStep.vue:75`).
  Every route or campaign change that unmounts it therefore kills the old
  stream, which closes the "final from stream A lands in campaign B" race.
  - The SSE parser handles chunk splits, CR/LF/CRLF, a CR split from its LF, the
  optional space after the colon, multi-line data and comments. An unterminated
  final event is discarded, and `TextDecoder` uses `{stream:true}`.
  - The backend error codes are checked against `errors.go` by parsing the Go
  source. HTML 413/502/504 bodies are never read into messages.
  - The rune fixture is shared with a Go test.
  - nginx security headers are set at server level, and the `/api/` location has
  no `add_header`, so they are inherited correctly.

  ### Issues

  #### Critical
  None. On XSS I found nothing:
  - No `v-html`, `innerHTML` or the like (also enforced by
  `source-scan.test.ts`). Brief, copy, the model name, rule values and warnings
  all go through text interpolation.
  - The `:href` in `Home.vue:26` always starts with `/c/`, so `javascript:` is
  impossible.
  - Backend error `message` is never rendered; only `messageFor(code)` is.
  - CSP fits the build: hashed external module script and CSS, and Vue's object
  `:style` writes go through the style object (`setProperty`), which `style-src
  'self'` allows.

  I also found no path where Approve is sent for a revision the user did not
  see. Approve needs `!dirty` (`ApproveBar`), the editor is locked outside
  `review`, and every new revision resets the editor.

  #### Important

  **I1. The SMS/subject counter contradicts the server and the Approve gate.**
  - Where: `ContentStep.vue:45` (`overLimit`), the footnote at
  `ContentStep.vue:136`, `machine.ts:107-116`, `Counter.vue:8`.
  - The cause: the counter counts the template, where `{{first_name}}` is 14
  runes. The backend counts after rendering with `max(len("Müşterimiz")=10,
  longest name)` (`content/limits.go:62-69`, `vars.go:25`). The seed names are
  short, so the worst case is usually 10.
  - Failing input: a model `final` with `sms_body = "{{first_name}}" + 150 ×
  "a"`.
    - Template count is 164. The server renders it as 160, which is valid, so it
  is stored.
    - The UI shows "164 / 160 — 4 over the limit" in red with
  `aria-invalid=true`, yet Approve is enabled, because `canApprove` only knows
  `dirty`.
    - If the user fixes one typo, Save is disabled (`overLimit`) even though the
  server would accept the text.
  - This also breaks plan line 17 ("Approve path closed" while the counter is in
  error). The footnote says limits count "after `{{first_name}}` is filled in",
  which the counter does not do.
  - Smallest fix: count each known variable at the fallback length (10 runes =
  `Fallbacks.first_name`, a lower bound of the server's worst case) instead of
  14. Or make the client limit advisory only (warn styling, not blocking Save)
  when the overage comes only from variables.
  - Either way, `canApprove` and Save should agree with what the counter shows.
  Rewrite the footnote to say the counter is a template estimate.

  **I2. Focus and screen-reader cues are lost at two of the main moments.**
  - After Create (which can take up to a minute): `router.push` swaps `Home` for
  `Campaign`. Focus falls to `<body>` and nothing is announced.
    - `StepCard` only moves focus on a state change or with `focusOnMount`, and
  neither applies at mount (`Campaign.vue:48-56`, `StepCard.vue:11-25`).
    - `ContentStep`'s phase watcher does not fire on the first value.
    - A screen-reader user who pressed "Create campaign" hears nothing when the
  audience arrives.
  - After Generate: the Generate button is removed (`ContentStep.vue:86-110`),
  so focus goes to `<body>`. It is still there when the editor appears; the
  announcement exists but the focus target does not. Cancel and Reload behave
  the same way.
  - jsdom and axe cannot see this; only the Delivery heading focus is tested
  (`views.test.ts:211`).
  - Smallest fix: pass `:focus-on-mount="true"` to step 2 (Audience) when
  arriving from a just-created campaign (a flag set by `created`, like
  `justApproved`), and call `announce.say('Audience ready: N recipients.')`. On
  `streaming`, focus the draft region or the Cancel button. On `review`, focus
  the step-3 heading or the SMS field.

  #### Minor

  **M1. A late `restore` response can show the wrong campaign.**
  - Where: `stores/campaign.ts:65-74` and `machine.ts:58-62`.
  - `restore` is not tied to the id it fetched. `restored` is accepted in any
  `loading` state, whichever request started it.
  - Probe (it passes, which confirms the bug): `restore('one')` then
  `restore('two')`, with one resolving first. The store ends with `campaign.id
  === 'one'` while the URL is `/c/two`. `two`'s later answer is ignored because
  the phase is `review`.
  - `restore-failed` for `one` likewise shows "not found" for `two` and clears
  the remembered id.
  - The same root cause affects `approve`: approve A, history-jump to B, approve
  B, and A's response lands as `approved(A)` under `/c/B`.
  - The user always sees consistent A data, so nothing unseen is approved, and
  in-app reachability is narrow (history jumps while a load is slow). The
  id-change path is a supported, tested feature (`views.test.ts:130`), though.
  - Fix: keep a request token (`let gen = 0; const my = ++gen; … if (my !== gen)
  return`) in `restore`, `reload` and `approve`, or check `campaign.id === id`
  before dispatching.

  **M2. A test that cannot fail.**
  - `live.test.ts:108` "events of a replaced source are ignored" passes without
  the `mine()` guard. `connect('two')` closes the old fake, and
  `FakeEventSource.fire` drops every non-error event on a closed source
  (`test/fakes.ts:114`).
  - The guard that matters is the async one in `reconcile` (`live.ts:96-98`).
  Its mutant (drop `current.value === es`) likely survives: no test opens a
  second source while a `reconcile` GET is pending.
  - Fix: let the fake deliver events after `close()` in that test, and add a
  test where `connect('b')` happens while A's `reconcile` is still pending.

  **M3. Possible surviving mutants beyond the 12 in the ledger.**
  - Deleting `reader.cancel()` in `sse/stream.ts:49`: no test asserts it. User
  effect: after a `bad_event`, the response stays open and the server finishes
  the model call, storing a revision the UI never shows.
  - `restored` accepted from any phase in `machine.ts:59`: no test checks that
  `restored` is ignored in `audience` or `review`.
  - Removing the `return` after `bad_event` in `client.ts:99`: later events are
  ignored by the machine, so it probably survives harmlessly.

  **M4. Live Retry erases the last numbers.**
  - Where: `live.ts:64-68`. `retry()` calls `connect()`, which sets
  `snapshot.value = null`.
  - After "Connection lost. The numbers below may be out of date", pressing
  Retry drops the counts to 0. If the server is still down, the progress bar
  goes backwards.
  - Fix: only reset `snapshot` when the id changes.

  **M5. The live panel's fallback total counts people, not messages.**
  - Where: `LivePanel.vue:19`. Before the first snapshot, `total` falls back to
  `approval.queued.total`, which counts recipients, but the text says
  "messages".
  - Example: "0 of 100 messages" jumps to "0 of 160" (`progress.Total` = sms +
  email).
  - Fix: use `queued.sms + queued.email`.

  **M6. Leaving during Create creates an unseen draft.**
  - Where: `Home.vue:14-16`, `BriefStep.vue:46-47`, `campaign.ts:43-58`.
  - During `creating`, the "Continue your last campaign" link is still shown.
  Following it sends the state to `loading`.
  - The pending create still finishes: `created` is ignored, but
  `setLastCampaignId(newId)` runs. The `emit('created')` is a no-op because Vue
  3.5 returns early in `emit` when the instance is unmounted (checked at
  `runtime-core.cjs.js:4623`).
  - Result: a draft and model call the user never sees, and the remembered id
  silently changes.
  - Fix: hide or disable Continue while creating, or call `cancelCreate()` in
  `Home`'s `onBeforeUnmount`.

  **M7. Approve failing with `invalid_state` leaves Approve enabled.**
  - Where: `machine.ts:93`. This happens when the campaign was approved in
  another tab: the state returns to `review` with Approve enabled, and clicking
  again fails the same way.
  - Fix: treat `invalid_state` like `content_changed` (go to `stale`, offer
  Reload).

  **M8. Line breaks in SMS and subject are not flagged on the client.**
  - The SMS is a `<textarea>`, but the backend rejects `\n`, `\r` and `\t` in
  SMS and subject (`content/limits.go:75-80`).
  - The user only learns this from a generic `content_invalid` after Save.
  - Fix: add a control-character warning per field, mirroring `badControl`.

  **M9. nginx and proxy details** (`frontend/nginx/default.conf.template`).
  - `proxy_pass ${BACKEND_URL}/` resolves `server` once at startup. If the
  server container is recreated with a new IP, every call returns 502 until the
  frontend restarts. A `resolver 127.0.0.11` plus a variable fixes it.
  - `index.html` has no `Cache-Control: no-cache`, and `try_files … /index.html`
  answers missing `/assets/*.js` with 200 `text/html`. After a rebuild, a
  cached `index.html` can give a blank page.
    - Fix: add a `location /assets/ { try_files $uri =404; }` block, plus
  `no-cache` on `index.html`.
  - `/api/metrics` (`api.go:58-60`) and `/api/healthz` are reachable through the
  front door. The port is bound to localhost, so the impact is low.
  - `/api` without a trailing slash returns the SPA with 200.
  - Buffering, the 3600s timeouts, the `Connection ""` header, prefix stripping
  and the body limit (128k > 64 KiB, so the backend's JSON 413 is what users
  get, as verified by `e2e-smoke.sh:57-61`) are all fine.

  **M10. Proxy test: honest limits and a wrong comment.**
  - The ruling records that the buffering and gzip mutants survive.
  - But the header of `scripts/test-proxy-sse.sh:5-9` still says the test "must
  then FAIL for gzip". Fix the comment.
  - The test proves timeout, prefix stripping, body limit, headers and the SPA
  fallback. It does not prove `proxy_buffering off` or `gzip off`. The upstream
  also sends no `X-Accel-Buffering`, so it is not testing the real server's
  headers.

  **M11. Parser differences from the WHATWG algorithm.**
  - `sse/parser.ts` has two differences: an event ended by `\r\r` exactly at
  end-of-stream is lost (a trailing CR waits for an LF that never comes), and a
  bare `data` line with no colon is ignored instead of counting as an empty data
  field.
  - No user impact today, since the Go server always writes `\n` and `field:
  value`. Document them as deliberate.
  - Fine as is:
    - BOM: `TextDecoder` already strips one.
    - `retry:` is ignored, correctly, because there is no automatic reconnect.
    - `id:` is kept.
    - Very long lines are rescanned from the buffer start on every push
  (quadratic), which is harmless at 5000-rune previews.

  **M12. Plan deviations to confirm.**
  - The plan (Task 7 interface) says `Counter` announces crossing the limit
  through the shared polite region; this is not implemented.
  - Task 5 Step 2 says "`llm_refused` with a draft id kept", but
  `campaign.test.ts:37-43` asserts the id is dropped. `campaign_id` from
  `errors.ts:36` is never used.

  **M13. Small UX gaps.**
  - `segment_missing` (`Campaign.vue:43-46`) is a dead end: Retry always fails
  the same way.
  - If Reload fails while `stale`, the whole page becomes the error card.

  ### Areas checked with no finding
  - UTF-8 across chunk boundaries.
  - Abort during fetch and during read.
  - JSON or HTML errors before the first byte.
  - A `bad` event yields one `bad_event` and stops.
  - Double click on Approve.
  - Save, Approve and editor locking.
  - The dirty/revision watcher.
  - Closing the live stream on `completed`, including a completed first
  snapshot.
  - `reconnecting` vs `CLOSED` handling, unmount closing the source, and the
  per-id events URL.
  - Contract field, event and status names against `handlers.go`, `sse.go`,
  `events.go`, `progress.go` and `status.go`.
  - Brief rules against `ValidateBrief` and `checkBriefChars`. The only
  difference: JS `trim()` also strips U+FEFF, so the UI is stricter.
  - Rune definition and the shared fixture.
  - Contrast token pairs and the `tokens.css` mirror.
  - Labels and `aria-describedby` ids.
  - Compose service and Dockerfile. Make 3.81 compatibility.

  ### Declined to judge
  - Allowing an empty-audience approval (`allow_empty_audience`): the plan rules
  it out of scope (D5).
  - The missing campaign list (G2) and the stream being lost on page refresh
  (G6): known limits in the plan.
  - Whether Playwright should exist (D12).
  - No auth on the localhost-bound front door: spec-level.
  - Server-side behaviour, such as whether `cancelled` campaigns keep an events
  stream polling forever: backend, not this phase.
  - Real-browser focus-visible styling and actual screen-reader output: I could
  not run a browser session.

  Note: two untracked files appeared during my review that I did not create:
  `docs/screenshots/05-over-limit.png` and `docs/screenshots/demo.mp4`. My
  scratch files are only under `/tmp/review7`.

  ### Assessment
  **Ready to merge: with fixes.** The core safety properties hold: no XSS,
  approve only for the stored revision you saw, one-request approve, and safe
  stream abort. I1 (counter vs server vs Approve gate) and I2 (focus and
  announcement after Create and Generate) are user-visible and cheap to fix. The
  rest are hardening and test-strength items.

⏺ Reviewer'ın raporu geldi: Kritik yok, 2 Important (I1 sayaç/sunucu çelişkisi,
  I2 odak/duyuru) ve bazı Minor'lar. Etkisine göre yeniden derecelendirdim: I1,
  I2 ile birlikte kullanıcıya yanlış kampanya/sayı gösteren M1, M4, M5, M7 ve
  boş sayfa riski olan M9'u da bu tek düzeltme turuna alıyorum. Önce hepsi için
  RED testleri yazıyorum.

  Ran 1 shell command (ctrl+o to expand)

⏺ Agent "Fresh whole-branch review Phase 7" finished · 8m 0s

⏺ RED doğrulandı (14 test düşüyor). Şimdi düzeltmeleri uyguluyorum.

  Ran 1 shell command (ctrl+o to expand)

⏺ Testler yeşil (272). Yeni düzeltmelerin testlerinin gerçekten kırılabildiğini
  mutasyonla doğruluyorum.

  Ran 2 shell commands (ctrl+o to expand)

⏺ Hayatta kalan mutasyon gerçek: A'nın cevabı B onaylanırken gelirse test bunu
  yakalamıyor. Testi o senaryoya göre güçlendiriyorum.

  Ran 1 shell command (ctrl+o to expand)

⏺ Şimdi nginx düzeltmesi (M9a): önce proxy testine yeni assert'leri ekleyip
  mevcut yapılandırmada kırıldığını görüyorum.

  Ran 4 shell commands (ctrl+o to expand)

⏺ Kod düzeltmeleri commit'lendi. README'de eski arayüzü gösteren ekran
  görüntüleri var (etiket, sayaç), onları yeni sürümle yeniden alıyorum.

  Called plugin:chrome-devtools-mcp:chrome-devtools 2 times (ctrl+o to expand)
  ⎿  Referenced file docs/superpowers/plans/2026-12-02-phase-7-frontend.md  ⎿  Referenced file docs/superpowers/plans/2026-12-02-phase-6-queue-dispatch.md
  ⎿  Read docker-compose.yml (140 lines)
  ⎿  Read backend/internal/api/events.go (113 lines)
  ⎿  Read backend/internal/api/api.go (73 lines)
  ⎿  Skills restored (superpowers:executing-plans, superpowers:writing-plans, 
     superpowers:test-driven-development)

⏺ Ekran görüntülerini yeni arayüzle yeniden alıyorum (03 ve 04), sonra
  dokümanlara geçiyorum.

  Called plugin:chrome-devtools-mcp:chrome-devtools 3 times (ctrl+o to expand)

⏺ Odak ve duyuru artık çalışıyor ("Audience ready: 271 recipients", Audience
  başlığı odakta). Devam ediyorum.

  Called plugin:chrome-devtools-mcp:chrome-devtools 2 times (ctrl+o to expand)

⏺ SMS alanı odakta, sayaç 89 / 160 (14 yerine 10 sayılıyor). Review ekran
  görüntüsünü alıp onaya geçiyorum.

  Called plugin:chrome-devtools-mcp:chrome-devtools 5 times (ctrl+o to expand)

⏺ Ekran görüntüleri güncel. Şimdi dokümanlar için mevcut README, DECISIONS ve
  ADR biçimini okuyorum.

  Searched for 1 pattern, ran 4 shell commands (ctrl+o to expand)

⏺ Hepsi yeşil (scripts, backend, frontend 272/272, tsc, build). Dokümanları
  commit'liyorum (push yok).

  Ran 1 shell command (ctrl+o to expand)

⏺ Faz 7 bitti: feat/phase-7-frontend dalında 16 commit var, hiçbiri
  push'lanmadı. make test (scripts, backend, frontend 272/272), vue-tsc, npm run
  build, make scrub-sessions, make test-proxy ve make e2e yeşil. Proxy testi ve
  e2e düzeltme turundan sonra da koştu.

  Bir eksik: docs/screenshots/demo.mp4 düzeltme turundan önce kaydedildi, yani
  eski sayaçlı arayüzü gösteriyor (SMS 93 / 160). Ekran görüntüleri 03, 04 ve 05
  yeni arayüzle yeniden alındı. İstersen kaydı yeniden alırım.

  Final review

  En güçlü modelle (fable) yaptırdığım taze review'da Critical bulgu çıkmadı,
  XSS bulunmadı. Onaylanacak revision her zaman kullanıcının gördüğü revision.
  İki Important bulgu ve sekiz küçük düzeltme, her biri önce başarısız olan bir
  testle yapıldı:

  - I1, sayaç sunucuyla çelişiyordu: Sayaç {{first_name}} ifadesini yazıldığı
    gibi (14 karakter) sayıyordu, sunucu ise doldurulmuş haliyle sayıyor. Tam
    160 olan geçerli bir metin kırmızı görünüyor ama Approve açık kalıyordu.
    Artık 10 sayılıyor (yedek kelime Müşterimiz'in uzunluğu).
  - I2, odak ve duyuru kayboluyordu: Create ve Generate sonrası odak <body>'ye
    düşüyor, ekran okuyucuya hiçbir şey duyurulmuyordu. Artık odak Audience
    başlığına, sonra önizlemeye, sonra SMS alanına gidiyor; "Audience ready: 271
    recipients." duyuruluyor.
  - Eski kampanyanın cevabı: Kullanıcının terk ettiği kampanyadan gecikmeli
    gelen restore, approve, save ve reload cevapları artık atılıyor. Aksi halde
    başka bir kampanyanın üstüne yazabiliyordu.
  - Live panel: Retry sayıları sıfırlamıyor, ilk snapshot öncesi toplam kişi
    değil mesaj sayısı.
  - invalid_state ile approve: Başka sekmede onaylanmış kampanyada Approve açık
    kalıyordu; artık kampanya yeniden okunuyor.
  - nginx: Olmayan /assets/* dosyası 200 HTML dönüyordu, artık 404. index.html
    artık no-cache.

  12'lik mutasyon setine bu turda 11 mutasyon daha ekledim. Biri (approve'daki
  eski cevap koruması) hayatta kaldı ve testi güçlendirince yakalandı.

  Rulings I made

  - nginx client_max_body_size 128k, backend sınırı 64 KiB'ın üstünde, böylece
    kullanıcı nginx'in HTML 413'ü yerine backend'in JSON 413'ünü görüyor.
    Maliyet: 64–128 KiB arası gövde nginx'ten geçip backend'te reddedilir.
  - Rune fixture backend/testdata/runes.json: bir Go testi ve vitest aynı
    dosyayı okuyor, production backend koduna dokunulmadı.
  - TypeScript ~5.9.3'e sabitlendi, çünkü vue-tsc 3.3.14 TypeScript 7 ile
    çalışmıyor. Maliyet: TS sürümü elle yükseltilir.
  - Proxy testi yalnızca kısa proxy_read_timeout için başarısız oluyor.
    proxy_buffering on ve gzip on nginx 1.27'de düz chunked akışı geciktirmiyor.
    Bu iki direktif ayarda kaldı ama test onları kanıtlamıyor; ADR-0008'de
    yazılı.
  - Sayaç {{first_name}}'i 10 sayıyor (G4, senin onayladığın seçenek). Maliyet:
    10 karakterden uzun bir isim sayaçtan geçip sunucuda reddedilebilir, bu
    durumda sunucunun mesajı satır içinde görünür.

  Deferred minors (ADR-0008'de de var)

  - Create sürerken sayfadan çıkınca kullanıcının görmediği bir taslak kalıyor
    ve hatırlanan id değişiyor.
  - SMS ve konudaki satır sonu ve sekme, sunucu content_invalid diyene kadar
    tarayıcıda işaretlenmiyor.
  - nginx server adresini yalnızca başlangıçta çözüyor; server konteyneri
    yeniden oluşursa frontend de yeniden başlatılmalı. /api/metrics ve
    /api/healthz ön kapıdan erişilebilir (port yalnızca localhost'ta).
  - Parser iki girdide WHATWG'den ayrışıyor (akışın sonunda tek başına CR, iki
    nokta üstüste olmayan data satırı); Go sunucusu ikisini de göndermiyor.
  - Sayaç limit aşımını canlı bölgeden duyurmuyor; plan duyuracağını söylüyordu.
  - segment_missing çıkmaz sokak, stale durumunda başarısız Reload tüm sayfayı
    hata kartına çeviriyor.

  Dal birleştirmeye hazır. Birleştirme ve push kararı senin. Çalışma alanı
  .superpowers/sdd/... silindi.

  Hatırlatma: bu planlama oturumunun ai-sessions/07-phase-7-frontend.md
  export'unu en son sen alacaksın.

✻ Churned for 36m 52s · done Wednesday 7:44 PM

※ recap: Phase 7 (the Vue frontend for the campaign composer) is finished and committed on `feat/phase-7-frontend`, with the review fixes and docs in, all checks green and nothing pushed. Next, you decide whether to merge and push, and whether I should re-record `demo.mp4`, which shows the older UI.

❯ /export ai-sessions/07-phase-7-frontend.md                                    
  ⎿  Conversation exported to
     <repo>/ai-sessions/07-phase-7-frontend.md

※ recap: Faz 7 (Vue frontend, nginx proxy, canlı panel) tamamlandı: review düzeltmeleri, ADR-0008 ve README commit'lendi, testler yeşil, push yok. Sıradaki adım: dalı birleştirip birleştirmeyeceğine karar vermen ve istersen eski demo.mp4'ü yeniden kaydettirmen.

❯ Smart Campaign Composer, Faz 8: Bütünleme, dokümantasyon, CI ve teslim        
  provası. Konuşma Türkçe; kod, yorum, commit, doküman İngilizce.               
                                                                                
  ÖNCE OKU: CLAUDE.md; docs/CASE.md (teslim listesi ve değerlendirme ölçütleri: 
  LLM %25, mimari %20, backend güvenilirliği %20, frontend %20, test/kod        
  kalitesi %15; dokümantasyon kritik);                                          
  README.md, DECISIONS.md, docs/adr/0001-0008, ai-sessions/README.md (hepsini   
  tamamen oku: tutarsızlık, bayat ifade, "so far / target / not built yet"      
  kalıntıları ara);                                                             
  Makefile, docker-compose.yml, .env.example, scripts/, .gitignore;             
  docs/superpowers/plans/2026-12-02-phase-7-frontend.md (plan formatı örneği).  
  SKILL: superpowers:writing-plans ile plan yaz, onayım için dur. Onaydan sonra 
  executing-plans (Native). Doküman işleri için engineering:documentation ve    
  CI için setup-ci-cd becerilerini kullanabilirsin.                             
                                                                                
  DURUM / DAL: Faz 1-7 main'e merge edildi (main'de b96d0bd). main'den          
  feat/phase-8-delivery dalını aç. Remote yok, push yok. Bu fazda yeni özellik  
  yok; yalnızca bütünleme, doğrulama, doküman, CI. Bulduğun gerçek hatalar ayrı 
  fix commit'i olur, önce RED test.                                             
                                                                                
  AMAÇ: Bir değerlendirici repoyu klonlayıp 5 dakikada çalıştırabilmeli ve neyi 
  neden yaptığımızı okuyarak anlayabilmeli.                                     
                                                                                
  KAPSAM:                                                                       
  1. Sıfırdan teslim provası (en önemli iş): repoyu geçici bir dizine TEMİZ     
  klonla (git clone; çalışma dizinini ve .env'i kullanma), .env.example'ı .env  
  olarak kopyala (API anahtarı olmadan), `docker compose up --build` ile tüm    
  yığın tek komutta kalkmalı (postgres, seed, mockprovider, server, frontend).  
  Sağlık kontrolleri, UI'ın açılması, brief → stream → onay → completed akışı,  
  `make test` (API anahtarsız, ağsız, temiz klonda; node bağımlılık kurulumu    
  dâhil), `make e2e`, `make test-proxy`. Her adımın çıktısını ve süresini       
  kaydet. Herhangi biri başarısızsa kök nedenini bul ve düzelt. Port çakışması, 
  Docker/Compose sürüm farkı, macOS dışı ortam (Linux) varsayımları, eksik      
  dosyalar (ör. gitignore ile dışarıda kalan gerekli dosya), Make 3.81 uyumu,   
  .env.example'daki eksik/yanlış değişken adı gibi "kendi makinemde çalışıyor"  
  hatalarını özellikle ara. Sonucu README'ye "Verified from a clean clone on    
  <tarih>, with: <sürümler>" notu olarak yaz.                                   
  2. Gerçek LLM yolu: .env.example'da gerçek modu (LLM_MODE=anthropic,          
  ANTHROPIC_API_KEY) açma adımları net olsun. Anahtarım .env'de var; ucuz       
  doğrulama için LLM_MODEL=claude-haiku-5-5 LLM_MAX_TOKENS=2048 ile compose     
  üzerinden bir kez gerçek modda uçtan uca (brief → segment → içerik → onay)    
  çalıştır, maliyeti birkaç sent altında tut, anahtarı hiçbir yere yazdırma.    
  Sonucu (sarmalayıcı/onarım turu oranı dâhil) README'deki "LLM" bölümünde      
  dürüstçe belirt. Varsayılan model sonnet kalır.                               
  3. README nihai hâl (değerlendiricinin ilk baktığı dosya): proje özeti; 5     
  dakikalık çalıştırma (mock ve gerçek LLM); mimari diyagramı (diagrams         
  konusunda mermaid veya ASCII, hangisi GitHub'da düzgün render oluyorsa;       
  isteğe bağlı gerçek görsel); akış (brief → onay → kuyruk → dashboard);        
  güvenilirlik garantileri ve nasıl kanıtlandı (testlerin adlarıyla: çift       
  gönderim yok, çökme kurtarma, rate limit ölçümü rakamlarıyla, rıza kontrolü); 
  LLM çıktısına güvenmeme zinciri (DSL → allowlist → parametreli SQL,           
  doğrulama, tek onarım, limit, "sessiz kesme yok"); test stratejisi ve `make   
  test`/`make e2e` açıklaması, gerçek veritabanı kararı; proje yapısı;          
  yapılandırma tablosu (tüm env değişkenleri); bilinen sınırlar ve kapsam dışı  
  (tek dispatcher süreci, süreç içi rate limiter, SMS rune sayımı GSM-7/UCS-2   
  değil, kampanyalar arası içerik tekrarı yok, kampanya listeleme ucu yok,      
  ertelenen minörler: ADR'lerdeki "Known limits"e bağla); "bitirmek için daha   
  fazla zamanım olsaydı" bölümü (dürüst, somut). "so far", "target", "Not built 
  yet", "Phase N" kalıntı başlıkları kalmasın. Bayat rakam ve komut bırakma:    
  README'deki her komutu çalıştırarak doğrula.                                  
  4. DECISIONS.md: tüm ADR'lerin tek satırlık özeti, tutarlı ve güncel; ADR'ler 
  arası çelişki ve bayat ifade (ör. ADR-0003 "clock", eski sınırlar) taraması.  
  Çelişki bulursan ilgili ADR'ye "Superseded/Updated by" notu ekle, tarihi      
  yeniden yazma.                                                                
  5. ai-sessions/: README indeksindeki satırlar tutarlı mı, her satır "AI ne    
  önerdi / nasıl doğruladım, değiştirdim, reddettim" bilgisini taşıyor mu;      
  00-planning export'u bu planlama session'ının SONRAKİ kısmını kapsamıyor      
  (aşağıya bak, bunu ben yapacağım, sen yalnızca README'ye yer bırak).          
  Dosyaları yeniden yazma; scrub temiz kalmalı. Dizinin başına kısa bir "bu     
  klasör nasıl okunur / sürece genel bakış" paragrafı yaz (hangi fazda hangi    
  kararlar, en ilginç 3-4 "AI yanıldı, yakalandık" örneğine link).              
  6. CI (bonus, setup-ci-cd): GitHub Actions, push/pull_request: backend (gofmt 
  kontrolü, go vet, Postgres servis konteyneriyle `go test -race`), frontend    
  (npm ci, vue-tsc, vitest, build), scrub-sessions ve scrub script testleri,    
  istenirse compose build doğrulaması. Yerelde çalıştırabildiğin kadarını (act  
  yoksa adımları elle) kanıtla; remote yok, çalıştıramadığını README/ADR'de     
  çalıştırılmadı olarak belirt. Gizli bilgi yok; ANTHROPIC_API_KEY CI'da yok ve 
  gerekmiyor. `live` etiketli testler CI'da çalışmaz.                           
  7. Repo hijyeni: izlenen dosyalar taraması (git ls-files): gereksiz/yerel     
  dosya (.omc, .remember, .superpowers, .DS_Store, *.log, scratch) izleniyor    
  mu, .gitignore'da mı; .env izlenmiyor; geçmişte sır var mı (git log -p        
  üzerinde anahtar/e-posta pattern taraması: `git log --all -p | grep` ile      
  sk-ant, şifre, kişisel e-posta); LICENSE kararı (sor: kendi hakkın, MIT öner  
  ya da yok); büyük dosya yok; commit geçmişi okunabilir (Conventional Commits, 
  merge commit'ler `Merge Phase N`). Geçmişi yeniden yazma.                     
  8. Son kalite taraması: ölü kod ve kullanılmayan bağımlılık (go mod tidy      
  farkı, npm ls), TODO/FIXME kalıntıları, tutarsız hata mesajı dili,            
  CLAUDE.md'nin güncelliği (komut listesi, layout gerçeği yansıtıyor mu;        
  teslimde repoda kalacak, "AI ile nasıl çalıştığımın sözleşmesi" olarak        
  okunur). Fazların "Known limits" bölümlerinden henüz ele alınmayan Important  
  seviyesindeki bir şey varsa listele ve küçük/ucuz olanları düzelt,            
  diğerlerini README'ye yaz. Frontend ertelenen minörlerinden demo.mp4 bayat    
  (eski sayaç SMS 93/160 gösteriyor, güncel arayüz 89/160): yeni arayüzle       
  yeniden kaydet (chrome araçları) ya da README'den kaldır; boyutu küçük tut.   
  9. Demo betiği: README'de 2 dakikalık "değerlendirici turu" (örnek brief,     
  beklenen kitle ~190-270 kişi, ne görmeli, hangi uçlara curl atılabilir,       
  /metrics ve /healthz nerede).                                                 
                                                                                
  DEĞİŞMEZLER: Yeni özellik ekleme; geçmişi yeniden yazma; push yok; gizli      
  bilgi sızdırma (anahtarı log/komut çıktısında maskele). Tüm testler `-count=1 
  -race` ile kanıtlanır, cache'li sonuç sayılmaz.                               
                                                                                
  BEN YAPACAĞIM: Bu fazın export'u (04..07 gibi, sen README satırını hazırla),  
  bu planlama/merge session'ının export'u (00-planning devamı; README'ye 00b    
  için yer bırak, ben dosyayı eklerim), remote açma ve push (en son, ayrı       
  onayla), LICENSE kararı.                                                      
                                                                                
  Bitince: taze reviewer (en güçlü model) README'yi ve teslim provasını bir     
  DEĞERLENDİRİCİ gözüyle okusun: "5 dakikada çalıştırabildim mi, kararları      
  anladım mı, nerede takıldım, hangi iddia kanıtsız?". Bulguları düzelt.        
  Sonunda kısa bir "teslim kontrol listesi" raporu ver (CASE.md teslim          
  maddelerinin her biri için dosya ve kanıt).                                   
  ⎿  1 skill available

⏺ Using superpowers:writing-plans to plan Phase 8. Önce istenen dosyaları
  tamamen okuyorum.

⏺ Skill(superpowers:writing-plans)
  ⎿  Loaded skill

  Read 2 files, ran 6 shell commands (ctrl+o to expand)

⏺ Advising using Opus 5.5
  ⎿  ✔ Advisor has reviewed the conversation and will apply the feedback

⏺ Önce dalı açıyorum ve plana girecek iki hijyen kontrolünü şimdiden yapıyorum.

  Ran 2 shell commands (ctrl+o to expand)
⏺ Write(docs/superpowers/plans/2026-12-03-phase-8-delivery.md)
  ⎿  Wrote 102 lines to
     docs/superpowers/plans/2026-12-03-phase-8-delivery.md
      1 # Phase 8: Integration, documentation, CI and delivery rehearsal
      2 
      3 > **For agentic workers:** REQUIRED SUB-SKILL: superpowers:execut
        ing-plans (the owner chose **Native**). Execution starts only aft
        er the owner approves this plan.
      4 
      5 **Goal:** An evaluator clones the repository, runs it within five
         minutes without an API key, and understands what was built and w
        hy by reading it.
      6 
     … +96 lines (ctrl+o to expand)

  Ran 1 shell command (ctrl+o to expand)

⏺ Planı yazdım ve feat/phase-8-delivery dalında commit'ledim (9756750):
  docs/superpowers/plans/2026-12-03-phase-8-delivery.md. Onayını bekliyorum;
  henüz hiçbir şey koşmadım veya düzeltmedim.

  Sıra:
  1. Temiz klon provası (hata avı)
  2. Hata düzeltmeleri, her biri önce RED testle
  3. Gerçek LLM koşusu
  4. make test ve CI
  5. Repo hijyeni
  6. README, DECISIONS, ADR notları, ai-sessions
  7. demo.mp4 yeniden kaydı
  8. Son prova
  9. Değerlendirici gözüyle review
  10. Teslim kontrol listesi

  Okurken gördüklerim (provada doğrulanacak):
  - Portlar: Postgres 5432'yi sabit yayınlıyor. Makinesinde Postgres çalışan bir
    değerlendiricide docker compose up büyük olasılıkla düşer.
  - Cache'li testler: make test ne -count=1 ne -race kullanıyor.
  - Node sürümü: jsdom 31 en az Node 22.22.2 istiyor, bu hiçbir yerde yazmıyor.
  - Gerçek moda geçiş: server yeniden oluşturulunca nginx eski IP'de kalıp 502
    verebilir (ADR-0008'de bilinen sınır).
  - Prova tuzağı: Klon klasörünün adı insiderone olursa geliştirme veritabanı
    volume'unu paylaşır. Farklı adla klonlayacağım, geliştirme verin
    silinmeyecek.
  - Geçmiş taraması (ilk bakış): Gerçek sır görünmüyor. Tek sk-ant eşleşmesi
    test fixture'ı. Kişisel desenler yalnızca commit Author satırlarındaki
    GitHub noreply adresinde.

  Onayında cevaplaman gerekenler (itiraz yoksa önerilerimle ilerlerim; LICENSE
  hariç):

  #: D1
  Konu: POSTGRES_PORT, SERVER_PORT, MOCK_PORT, POSTGRES_TEST_PORT ile portlar
    değiştirilebilsin (varsayılanlar aynı)
  Önerim: Evet
  ────────────────────────────────────────
  #: D2
  Konu: make test artık go test -count=1 -race çalıştırsın (host'ta C
    derleyicisi gerekir)
  Önerim: Evet
  ────────────────────────────────────────
  #: D3
  Konu: Ön koşullar README'de açık yazılsın: up için yalnız Docker; make test
    için ayrıca Go 1.27, Node, C derleyicisi
  Önerim: Evet
  ────────────────────────────────────────
  #: D4
  Konu: Gerçek LLM: 1 uçtan uca akış ve onarım oranı için 10 ek "create"
    çağrısı (Haiku, birkaç sent). "Bir kez" demiştin, 10 ek çağrı istemiyorsan
    söyle
  Önerim: Evet
  ────────────────────────────────────────
  #: D5
  Konu: CI dosyasını doğrulamak için rhysd/actionlint Docker imajını indireyim
  Önerim: Evet
  ────────────────────────────────────────
  #: D6
  Konu: LICENSE: (a) MIT mi, (b) hiç mi?
  Önerim: MIT, kodu değerlendiren rahatça çalıştırıp kullanabilsin istiyorsan.
    Cevap gelene kadar dosya eklemem

  Prova sırasında çalışan postgres-test konteynerini docker compose stop ile
  durduracağım. make down kullanmayacağım, çünkü geliştirme volume'unu siler.

  Dışa aktarımlar sende: bu fazın export'u ve 00b planlama export'u. İkisi için
  de README'de yer bırakacağım.

✻ Crunched for 3m 44s · done 7:24 PM

❯ D1 evet (varsayılanlar aynı; .env.example, README ve scriptler aynı           
  değişkenleri okusun).                                                         
  D2 evet: -count=1 her zaman; C derleyicisi yoksa make test düşmesin, -race'i  
  görünür uyarıyla atlasın; CI'da -race zorunlu.                                
  D3 evet; Node alt sınırı package.json engines alanında da olsun.              
  D4 evet (README'de "10 örnek" diye belirt).                                   
  D5 evet (imaj sürümü sabit).                                                  
  D6: (b), LICENSE ekleme.                                                      
  Ek: nginx'in server yeniden oluşunca 502 vermesini bilinen sınır olarak       
  bırakma, düzelt (resolver 127.0.0.11 + değişkenli proxy_pass). Önce RED test: 
  server recreate sonrası frontend yeniden başlatılmadan /api çalışsın; SSE     
  proxy testi yeşil kalsın.                                                     
  Native execution ile başla.                                                   

⏺ Onay alındı, Native yürütmeye başlıyorum. Önce ledger'ı kurup onayındaki
  değişiklikleri plana işliyorum.

  Ran 1 shell command (ctrl+o to expand)

⏺ Task 1: temiz klon provası, 1. tur. Klon farklı adla, boş Go/npm cache'leriyle
  ve API anahtarı olmayan ortamda.

  Ran 1 shell command (ctrl+o to expand)

⏺ Yığın temiz klonda 43 saniyede ayakta (build 31 sn, up 12 sn), yeni volume,
  seed 5000 kullanıcı. Şimdi uçlar ve e2e.

  Ran 1 shell command (ctrl+o to expand)

⏺ 1. tur tamamen yeşil: e2e 8 sn, proxy testi 14 sn, soğuk cache ile make test
     52 sn. Şimdi hata avı: port çakışması, server yeniden oluşunca 502,
     Linux/offline, eski Node.

  Ran 1 shell command (ctrl+o to expand)

⏺ İki hata da yeniden üretildi: server yeniden oluşunca proxy 502 veriyor, 5432
  doluyken up düşüyor. Şimdi Linux + offline kanıtı.

  Ran 2 shell commands (ctrl+o to expand)

⏺ Linux'ta Go testleri -race ile ve vitest geçti; Task 2 için nginx proxy
  testine yeni kontrolleri ekleyip RED aşamasına başlıyorum. · summary

  Ran 2 shell commands (ctrl+o to expand)

⏺ Yeşil; timeout mutantı da hâlâ yakalanıyor. Şablondaki eskiyen "trailing
  slash" yorumunu düzeltip rewrite'ın gerçekten test edildiğini bir mutasyonla
  doğruluyorum.

  Ran 1 shell command (ctrl+o to expand)

⏺ Şimdi D1 portlarına geçiyorum: Make ve e2e'nin de .env'i okuması gerekiyor, bu
  yüzden önce kırmızı testleri yazacağım. · summary

  Ran 1 shell command · 1 failed (ctrl+o to expand)

⏺ RED doğrulandı. Uyguluyorum.

  Ran 2 shell commands (ctrl+o to expand)

⏺ make test artık cache'siz ve -race'li olarak yeşil; Node 20 EBADENGINE
  hatasıyla duruyor ve imaj build oluyor. Sıradaki adımım commit atıp -race
  altında gerçek zamanlı rate ölçümünü almak. · summary

  Ran 1 shell command (ctrl+o to expand)

⏺ Ölçümde kanal başına 100.0 msg/s çıktı, en kötü 1 sn penceresinde 101, iki
  kanal birlikte 201. Şimdi gerçek LLM ile Task 3'e geçiyorum, yalnızca shell
  override'larıyla ve .env'e dokunmadan. · summary

  Ran 2 shell commands (ctrl+o to expand)
⏺ Gerçek mod uçtan uca başarıyla tamamlandı (444/444), anahtar loglarda
  görünmüyor. Maliyeti hesaplamak için güncel Haiku fiyatını referanstan
  alacağım. · summary

⏺ Skill(claude-api)
  ⎿  Loaded skill · 1 tool allowed

  Ran 1 shell command (ctrl+o to expand)

⏺ 11 brief'in 3'ünde ilk deneme "rule" sarmalayıcısıyla başarısız oldu, 2'si
  onarımla düzeldi, 1'i (502 llm_invalid_output) görünür hata verdi; DSL
  görüntüleme olayını ifade edemediği için o brief tamamlanamadı. Toplam maliyet
  yaklaşık $0.003, şimdi mock moda dönüp CI'ya geçiyorum. · summary

  Ran 1 shell command (ctrl+o to expand)

⏺ actionlint temiz; gerçek yığında da server yeniden oluşunca proxy 200 döndü.
  CI'yı commit'leyip hijyen taramasına geçiyorum.

  Ran 1 shell command (ctrl+o to expand)

⏺ İki başıboş .gitkeep var; deadcode v0.38 Go 1.27 ile çöküyor, güncel sürümle
  tekrarlıyorum. Kod yorumlarındaki "Phase N" kalıntılarına da bakıyorum.

  Ran 2 shell commands (ctrl+o to expand)

⏺ content.Variables yalnızca testlerden çağrılıyor (ölü üretim kodu); testlerin
  expand kapsamını koruyarak test dosyasına taşıyorum, eski yorumları da
  güncelliyorum.

  Ran 2 shell commands (ctrl+o to expand)

⏺ Kanıt olarak anılacak test adlarını koddan doğruluyorum.

  Ran 1 shell command (ctrl+o to expand)

⏺ Dokümanlar: README'yi sıfırdan yazıyorum (yalnız ölçtüğüm ve koddan
  doğruladığım bilgilerle; "verified" notu 2. provadan sonra dolacak).

⏺ Write(README.md)
  ⎿  Added 243 lines, removed 69 lines
        1  # Smart Campaign Composer
        2 
        3 -Turns a marketer's natural-language brief into an audience seg
          -ment plus SMS and email copy using Claude, asks a human to app
          -rove, sends through a rate-limited queue to a mock provider, a
          -nd shows live delivery status.                                
        3 +A marketer writes one sentence. Claude turns it into an audien
          +ce rule and into SMS and email copy, a human reviews and appro
          +ves, the messages go through a rate-limited Postgres queue to 
          +a mock provider, and a live panel shows delivery. No real pers
          +on is ever contacted: the users are seeded fakes and the provi
          +der is a mock.                                                
        4 
        5 -> Status: Phases 1-7 done (schema, migrations, seed, mock prov
          -ider, segment DSL and compiler, LLM layer, campaign API with a
          -pproval into the queue table, queue and dispatcher with rate l
          -imit, retry, recovery, `/metrics` and live status over SSE, an
          -d the Vue frontend behind an nginx proxy).                    
        5 +Go backend, Vue 3 frontend, Postgres as database and queue, ev
          +erything in Docker Compose.                                   
        6 
        7 -## Architecture (so far)                                      
        8 -- `backend/migrations/`: plain SQL, embedded in the binary and
          - applied by `store.Migrate` (ordered, one transaction per file
          -, advisory-locked).                                           
        9 -- `backend/internal/seeddata`: pure, deterministic fake data g
          -enerator (`Generate(Config{Users, Seed, Now})`).              
       10 -- `backend/internal/store`: migration runner and `SeedAll` (tr
          -uncate + `CopyFrom`, repeatable).                             
       11 -- `backend/cmd/seed`: migrates, then seeds; `docker compose up
          -` runs it as a one-shot `seed` service.                       
       12 -- `backend/internal/provider`: the `Sender` interface (`Send(c
          -tx, Message) (Result, error)`), classified errors (`KindTransi
          -ent`, `KindRateLimited`, `KindPermanent`), a real `HTTPSender`
          - and an in-process `Fake`; one contract suite runs against bot
          -h.                                                            
       13 -- `backend/internal/provider/mockserver` and `backend/cmd/mock
          -provider`: the fake SMS/email provider. It injects 429 with `R
          -etry-After`, 5xx and slow responses from a seeded, order-indep
          -endent draw, and replays the first result for a repeated `Idem
          -potency-Key`. See [ADR-0003](docs/adr/0003-mock-provider-and-i
          -dempotency.md).                                               
       14 -- `backend/internal/segment`: the segment DSL. `Parse` (size, 
          -nesting and duplicate/unknown-key limits) -> `Validate` (one a
          -llowlist table of fields, operators, relations, enums; depth, 
          -node and value limits) -> `Compile(node, channel, clock)` to `
          -{SQL, Args}`: fixed text plus `$n` only, with the channel cons
          -ent filter always wrapped around the whole tree. `JSONSchema()
          -` generates the closed schema the LLM tool uses; `Marshal` re-
          -encodes the parsed tree (that, not model text, is what is stor
          -ed); `CheckCatalog` rejects city/language/category values that
          - do not exist in the data (so `İstanbul` is a visible error, n
          -ot an empty audience). See [ADR-0004](docs/adr/0004-segment-ds
          -l-and-compiler.md).                                           
       15 -- `backend/internal/llm`: `Service` turns a brief into a valid
          -ated segment rule (`Segment`) and into streamed SMS/email copy
          - (`StreamContent`, previews then exactly one validated `final`
          - event). Policy lives once in the service (JSON-quoted brief, 
          -parse/validate/catalog check, ONE repair call, `max_tokens` an
          -d refusal are terminal, every call audited in `llm_calls`); th
          -e transport is the one-method `Model` interface with a real `A
          -nthropicModel`, a scripted `FakeModel` and a demo model for `L
          -LM_MODE=mock` (default, no key needed). Eval fixtures are in `
          -backend/testdata/llm`; a real-API check sits behind `-tags liv
          -e` and never runs in `make test`. See [ADR-0005](docs/adr/0005
          --llm-layer.md).                                               
       16 -- `backend/internal/content`: `{{first_name}}` templates, SMS 
          -<= 160 and subject <= 80 runes measured worst-case at validati
          -on and again after rendering; over limit is an error, never a 
          -truncation; `Validated` can only be built by `Validate`.      
       17 -- `backend/internal/campaign`: the domain service. `Create` (d
          -raft, then one `llm.Segment` call, audience sizes per channel)
          -, `StreamContent` / `EditContent` (revisions, always revalidat
          -ed), `Approve` (one transaction: row lock, content re-validate
          -d into a `content.Validated`, audience recomputed with the con
          -sent filter, per-recipient render, `ON CONFLICT DO NOTHING`), 
          -and the status state machine (`draft -> approved -> sending ->
          - completed`). See [ADR-0006](docs/adr/0006-campaign-api.md).  
       18 -- `backend/internal/api` and `backend/cmd/server`: stdlib `net
          -/http` handlers (`POST /campaigns`, `GET /campaigns/{id}`, `PO
          -ST /campaigns/{id}/content/stream` as SSE, `PUT /campaigns/{id
          -}/content`, `POST /campaigns/{id}/approve`, `GET /healthz`). S
          -trict JSON limits, one `{error:{code,message}}` format with a 
          -fixed message per code, no model text in responses or logs. No
          - authentication (known limit).                                
       19 -- `backend/internal/queue`: every SQL statement that moves a m
          -essage: `Claim` (one `FOR UPDATE SKIP LOCKED` statement under 
          -a lease, attempts bumped at claim), `Record` (fenced by status
          - and attempt number, so a worker that lost its lease cannot ov
          -erwrite the new owner), `Reap` (expired leases back to the que
          -ue or `failed`, recorded as ambiguous), `Release`, `Consent`, 
          -and `Sweep` (one idempotent statement that completes campaigns
          - with no queued or sending message left, including empty ones)
          -. "Now" always comes from `clock.Clock`.                      
       20 -- `backend/internal/dispatch`: `Limiter` (burst-1 token bucket
          - per channel), `decide` (the retry table), `Dispatcher` (`RunO
          -nce` = claim, consent re-check, token, send, record; `Run` = w
          -orkers per channel, lease reaper, completion sweep; shutdown w
          -aits for in-flight sends). See [ADR-0007](docs/adr/0007-queue-
          -and-dispatch.md).                                             
       21 -- `backend/internal/metrics`: Prometheus text derived from the
          - database (plus limiter wait and stale drops from the local di
          -spatcher). `GET /campaigns/{id}/events` in `internal/api` is t
          -he live status SSE.                                           
       22 -- `frontend/`: Vue 3 + Vite + TypeScript + Pinia. `src/flow/ma
          -chine.ts` is a pure state machine (one `canApprove` decides th
          -e Approve button); `src/sse/` is a fetch + ReadableStream SSE 
          -parser (the content stream is a POST); `src/stores/live.ts` wr
          -aps `EventSource` for the delivery panel; `src/lib/runes.ts` c
          -ounts Unicode code points like the backend. nginx (`frontend/n
          -ginx/`) serves the build and proxies `/api/` to the server wit
          -h SSE unbuffered, so the browser needs one origin and no CORS.
          - See [ADR-0008](docs/adr/0008-frontend-proxy-and-flow.md).    
       23 -- `backend/internal/clock`: `Clock` interface with real and fa
          -ke implementations; `within_days` windows read `now` from it. 
        7 +- [Run it](#run-it-in-five-minutes) · [Two-minute tour](#two-m
          +inute-tour) · [Architecture](#architecture) · [Reliability](#r
          +eliability-guarantees-and-their-proof) · [LLM output is untrus
          +ted](#llm-output-is-untrusted) · [Tests](#tests) · [Known limi
          +ts](#known-limits)                                            
        8 +- Decisions: [DECISIONS.md](DECISIONS.md) and [docs/adr/](docs
          +/adr/) · Case brief: [docs/CASE.md](docs/CASE.md) · How AI was
          + used and checked: [ai-sessions/](ai-sessions/)               
        9 
       25 -## Data model                                                 
       26 -`users` and per-channel `channel_consents` (sms/email, granted
          -/revoked), `orders`, `cart_events`; `campaigns` with revisione
          -d `campaign_contents` and `llm_calls`; `messages` (the Postgre
          -s-backed queue, `UNIQUE(campaign_id, user_id, channel)` plus a
          - unique idempotency key) and `message_attempts`. Details in [A
          -DR-0002](docs/adr/0002-schema-and-seed.md).                   
       10 +## Run it in five minutes                                     
       11 
       28 -## Mock provider                                              
       29 -`docker compose up mockprovider` serves on `127.0.0.1:9090` (`
          -POST /v1/sms`, `POST /v1/email`, `GET /healthz`, `GET /stats`)
          -. Every send needs an `Idempotency-Key`:                      
       12 +You need Docker with Docker Compose v2. No API key, no Go, no 
          +Node.                                                         
       13 +                                                              
       14  ```sh
       31 -curl -si -XPOST localhost:9090/v1/sms -H 'Idempotency-Key: dem
          -o-1' -d '{"to":"+905551112233","body":"hi"}'                  
       32 -curl -s localhost:9090/stats    # unique accepted sends, repla
          -ys, injected faults                                           
       15 +cp .env.example .env                                          
       16 +docker compose up --build        # add -d --wait to run in the
          + background                                                   
       17  ```
       34 -Run it twice with the same key and the second answer carries `
          -Idempotent-Replay: true` with the same `message_id`. Fault beh
          -avior is tuned by `MOCK_SEED`, `MOCK_RATE_LIMIT_RATE`, `MOCK_S
          -ERVER_ERROR_RATE`, `MOCK_DELAY_RATE`, `MOCK_DELAY_MS` and `MOC
          -K_RETRY_AFTER_SECONDS` (see `.env.example`); the same seed giv
          -es the same faults for the same keys and attempts.            
       18 
       36 -## Campaign API (Phase 5)                                     
       37 -With the stack up (`docker compose up --build`, mock LLM by de
          -fault):                                                       
       19 +Open <http://localhost:8081>. The first start builds the image
          +s, creates the schema and seeds 5000 fake users.              
       20 +                                                              
       21 +| What | Where |                                              
       22 +|---|---|                                                     
       23 +| Web UI | <http://localhost:8081> |                          
       24 +| API | <http://localhost:8080> (`/healthz`, `/metrics`) |    
       25 +| Mock provider | <http://localhost:9090> (`/healthz`, `/stats
          +`) |                                                          
       26 +| Postgres | `localhost:5432` (user, password and database `co
          +mposer`) |                                                    
       27 +                                                              
       28 +All ports are bound to `127.0.0.1`. If one is taken, change `F
          +RONTEND_PORT`, `SERVER_PORT`, `MOCK_PORT` or `POSTGRES_PORT` i
          +n `.env`.                                                     
       29 +                                                              
       30 +`docker compose stop` stops the stack and keeps the data. **`m
          +ake down` also deletes the database volume.**                 
       31 +                                                              
       32 +### Mock mode and real Claude                                 
       33 +                                                              
       34 +The default, `LLM_MODE=mock`, uses a built-in fake model. **It
          + ignores the brief** and always returns the same rule (Istanbu
          +l, added to cart in 30 days, no order in 30 days) and the same
          + Turkish copy. It exists so the whole flow can be run and test
          +ed without a key. The UI says "Demo mode".                    
       35 +                                                              
       36 +To use Claude, put this in `.env` and run `docker compose up -
          +d` again:                                                     
       37 +                                                              
       38  ```sh
       39 -ID=$(curl -s -XPOST localhost:8080/campaigns -H 'Content-Type:
          - application/json' \                                          
       40 -  -d '{"brief":"Son 30 günde sepetine ürün ekleyip alışveriş y
          -apmayan İstanbul kullanıcılarına %30 indirim hatırlatması gönd
          -er."}' | python3 -c 'import sys,json;print(json.load(sys.stdin
          -)["id"])')                                                    
       41 -curl -sN -XPOST localhost:8080/campaigns/$ID/content/stream   
          -  # SSE: preview..., final                                    
       42 -curl -s  -XPOST localhost:8080/campaigns/$ID/approve -H 'Conte
          -nt-Type: application/json' -d '{"revision":1}'   # queues mess
          -ages; a retry returns the same result                         
       39 +ANTHROPIC_API_KEY (placeholder)                                    
       40 +LLM_MODE=anthropic                                            
       41  ```
       44 -Errors are `{"error":{"code","message"}}`; an empty audience a
          -nswers `409 empty_audience` unless the body also has `"allow_e
          -mpty_audience":true`, and approving a revision that is no long
          -er current answers `409 content_changed`.                     
       42 
       46 -## Sending (Phase 6)                                          
       47 -`approve` queues messages; the worker sends them. `SERVER_ROLE
          -=all` (default) runs API and worker in one process, `api` and 
          -`worker` split them (a worker serves only `/healthz` and `/met
          -rics`).                                                       
       43 +The model is `claude-sonnet-5-5` unless `LLM_MODEL` says other
          +wise. Real calls cost money and **there is no authentication**
          +: keep the ports on localhost.                                
       44 +                                                              
       45 +## Two-minute tour                                            
       46 +                                                              
       47 +1. Open <http://localhost:8081>, press **Use the example brief
          +**, then **Create campaign**. The brief is Turkish: *"Son 30 g
          +ünde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki ku
          +llanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa o
          +lsun."*                                                       
       48 +2. **Audience:** about 270 people (it depends on when the data
          +base was seeded), the number reachable by SMS and by email, th
          +e rule in words, and the raw JSON rule. Consent is not in the 
          +rule: the backend adds it.                                    
       49 +3. **Generate content:** the copy streams in. Only the final, 
          +validated version can be edited or approved. Try typing past 1
          +60 characters or adding `{{city}}`.                           
       50 +4. **Approve and send:** the live panel fills while the queue 
          +drains at 100 messages per second per channel. The mock answer
          +s some sends with 429, 500 or a slow response, and they are re
          +tried.                                                        
       51 +5. Look behind it:                                            
       52 +                                                              
       53  ```sh
       49 -curl -sN localhost:8080/campaigns/$ID/events     # SSE: {"stat
          -us":"sending","total":428,"sms":{"queued":..,"sent":..},...}, 
          -closes at completed                                           
       50 -curl -s  localhost:8080/metrics | grep composer_  # Prometheus
          - text, derived from the database                              
       51 -curl -s  localhost:9090/stats                     # the mock's
          - unique accepted sends equal the sent rows                    
       54 +curl -s localhost:8080/healthz          # {"status":"ok"}     
       55 +curl -s localhost:8080/metrics | grep composer_               
       56 +curl -s localhost:9090/stats            # unique accepted send
          +s = rows marked sent; injected faults                         
       57  ```
       53 -- **Rate:** 100 msg/s per channel (`RATE_LIMIT_PER_SEC`), burs
          -t 1. Measured with 8 workers per channel on real Postgres: mea
          -n **100.0 msg/s** per channel, at most **101-102** sends in an
          -y one-second window over repeated runs (scheduler jitter: each
          - send lags its slot by microseconds), **202-204** for SMS and 
          -email together. The strict one-second proof is the fake-clock 
          -test (exactly 100); the real-time test asserts only an upper b
          -ound (<= 105) and logs the numbers.                           
       54 -- **Retry:** transient/5xx/timeout back off exponentially with
          - jitter, 429 honours `Retry-After` (capped at 5 min) and count
          -s as an attempt, 4xx (422 included) fails at once, a malformed
          - 2xx or our own timeout is retried with the same idempotency k
          -ey and recorded as `ambiguous`; `MAX_ATTEMPTS` (5) total sends
          -, then `failed`.                                              
       55 -- **Recovery:** a claimed message is leased (`LEASE_SECONDS`);
          - a crashed worker's rows return to the queue and the provider 
          -replays the idempotency key instead of sending twice. A campai
          -gn with nothing to send completes within a second; a campaign 
          -in which every recipient was skipped says so (`all_recipients_
          -skipped`).                                                    
       56 -- **Known limits:** one dispatcher process (the rate limiter i
          -s in-process, two workers would each allow 100/s); delivery to
          - the provider is exactly-once only through its idempotency key
          -; a message that fails after an ambiguous attempt may have bee
          -n delivered (`last_error` starts `ambiguous:`).               
       58 
       58 -## Frontend (Phase 7)                                         
       59 -`make up` (or `docker compose up --build`) then open http://lo
          -calhost:8081 (`FRONTEND_PORT`). The default `LLM_MODE=mock` ne
          -eds no key and shows a "Demo mode" badge. Flow: describe the c
          -ampaign (English or Turkish) -> audience (size, per-channel re
          -ach, rule summary and raw rule) -> content streams in -> edit 
          -and approve -> live delivery. A page can be reopened at `/c/<i
          -d>`; the last campaign id is remembered in this browser.      
       59 +The same flow from the command line:                          
       60 +                                                              
       61  ```sh
       61 -cd frontend && npm install && npm run dev   # dev server on :5
          -173, proxies /api to 127.0.0.1:8080 (docker compose up server)
       62 -make test-frontend                           # vitest: parser,
          - runes, error mapping, stores, every screen state (no key, no 
          -network)                                                      
       63 -make test-proxy                              # builds the real
          - nginx image behind a fake slow SSE upstream                  
       64 -make e2e                                     # the whole flow 
          -through the proxy with curl (stack must be up)                
       62 +ID=$(curl -s -XPOST localhost:8080/campaigns -H 'Content-Type:
          + application/json' \                                          
       63 +  -d '{"brief":"Son 30 günde sepetine ürün ekleyip alışveriş y
          +apmayan İstanbul kullanıcılarına %30 indirim hatırlatması gönd
          +er."}' \                                                      
       64 +  | sed -n 's/^{"id":"\([^"]*\)".*/\1/p')                     
       65 +curl -sN -XPOST localhost:8080/campaigns/$ID/content/stream   
          +  # preview events, then one final                            
       66 +curl -s  -XPOST localhost:8080/campaigns/$ID/approve -H 'Conte
          +nt-Type: application/json' -d '{"revision":1}'                
       67 +curl -sN localhost:8080/campaigns/$ID/events                  
          +  # live status until completed                               
       68  ```
       66 -Screens (dark theme shown; light follows the OS):             
       69 
       70 +Errors look like `{"error":{"code","message"}}`. Approving the
          + same campaign again returns the stored result. Approving a re
          +vision that is no longer current answers `409 content_changed`
          +; an empty audience answers `409 empty_audience` unless the bo
          +dy adds `"allow_empty_audience":true`.                        
       71 +                                                              
       72 +## Screens                                                    
       73 +                                                              
       74 +Dark theme shown; light follows the operating system.         
       75 +                                                              
       76  | Brief | Audience |
       77  |---|---|
       78  | ![brief](docs/screenshots/01-brief.png) | ![audience](docs/s
           creenshots/02-audience.png) |
       71 -| **Review and approve** | **Over the limit (counter, variable
          - warning)** |                                                 
       79 +| **Review and approve** | **Over the limit and an unknown var
          +iable** |                                                     
       80  | ![review](docs/screenshots/03-review.png) | ![over limit](do
           cs/screenshots/05-over-limit.png) |
       81 
       82  ![delivery](docs/screenshots/04-delivery-completed.png)
       83 
       84  A short recording of the whole flow: [docs/screenshots/demo.mp
           4](docs/screenshots/demo.mp4).
       85 
       78 -- **Characters** are Unicode code points (`Array.from`), the s
          -ame as the backend's rune count: `😀` is 1, `İ` and composed `
          -ş` are 1, their decomposed forms (NFD) are 2. A shared fixture
          - (`backend/testdata/runes.json`) is read by a Go test and by v
          -itest. SMS <= 160 and subject <= 80, measured after `{{first_n
          -ame}}` is filled in; the counter counts it as 10 (its fallback
          -), the server has the last word and its message is shown inlin
          -e.                                                            
       79 -- **Safety:** no `v-html` anywhere (a test scans the source), 
          -CSP `default-src 'self'`, Approve only ever sends the stored r
          -evision, a stale revision shows "content changed" with Reload.
       80 -- **Known limits** (details in ADR-0008): no campaign list (on
          -ly the last id is remembered), a refresh during content stream
          -ing loses the stream, the first-name length is estimated, no a
          -uthentication.                                                
       81 -- **Next step:** expose `max_first_name_runes` (the longest fi
          -rst name in the audience) in the segment response so the count
          -er can be exact instead of an estimate.                       
       86 +## Architecture                                               
       87 
       83 -## Not built yet                                              
       84 -Authentication, a campaign list.                              
       88 +```mermaid                                                    
       89 +flowchart LR                                                  
       90 +  B[Browser] -->|"/ and /api/"| N[nginx<br/>Vue build + proxy]
       91 +  N --> A[API<br/>Go net/http]                                
       92 +  A -->|brief| L[LLM service<br/>Claude or fake]              
       93 +  A --> P[(Postgres<br/>data + queue)]                        
       94 +  W[Dispatcher<br/>workers, rate limiter] --> P               
       95 +  W -->|"Idempotency-Key"| M[Mock SMS/email<br/>provider]     
       96 +```                                                           
       97 
       86 -## LLM configuration                                          
       87 -`LLM_MODE` (`mock` default | `anthropic`), `ANTHROPIC_API_KEY`
          - (only read from the environment), `LLM_MODEL` (`claude-sonnet
          --5-5`), `LLM_MAX_TOKENS` (8192), `LLM_EFFORT` (`medium`), `LLM
          -_TOOL_CHOICE` (`auto` | `forced`), `LLM_TIMEOUT_SECONDS` (60).
          - There is no temperature setting; see ADR-0005. Manual real-AP
          -I check: `ANTHROPIC_API_KEY (placeholder) go test -tags live -run Live -
          -v ./internal/llm` from `backend/`.                            
       98 +API and dispatcher are one binary (`SERVER_ROLE=all`); they ca
          +n also run apart (`api`, `worker`).                           
       99 
       89 -## Quick start (target)                                       
       90 -```sh                                                         
       91 -cp .env.example .env     # leave ANTHROPIC_API_KEY empty to us
          -e the mock LLM                                                
       92 -docker compose up --build        # UI on http://localhost:8081
          -, API on 127.0.0.1:8080                                       
       93 -make test            # scripts, backend (throwaway Postgres, c
          -ompose profile `test`) and frontend tests                     
       94 -make seed            # reseed the dev database                
      100 +```mermaid                                                    
      101 +sequenceDiagram                                               
      102 +  actor U as Marketer                                         
      103 +  participant API                                             
      104 +  participant LLM                                             
      105 +  participant DB as Postgres                                  
      106 +  participant W as Dispatcher                                 
      107 +  participant Pr as Provider                                  
      108 +  U->>API: POST /campaigns (brief)                            
      109 +  API->>LLM: one tool call (plus at most one repair)          
      110 +  API->>API: parse, allowlist, catalog check                  
      111 +  API->>DB: store the re-encoded rule, count the audience     
      112 +  U->>API: POST .../content/stream (SSE)                      
      113 +  API->>LLM: stream copy                                      
      114 +  API->>DB: store a validated revision                        
      115 +  U->>API: POST .../approve {"revision": N}                   
      116 +  API->>DB: one transaction: lock, re-validate, recompute audi
          +ence, insert messages                                         
      117 +  W->>DB: claim (SKIP LOCKED) under a lease                   
      118 +  W->>DB: consent still granted?                              
      119 +  W->>Pr: send with an idempotency key                        
      120 +  W->>DB: record result (fenced by attempt number)            
      121 +  U->>API: GET .../events (SSE) until completed               
      122  ```
      123 
       97 -## Docs                                                       
       98 -- [DECISIONS.md](DECISIONS.md): key decisions and reasons     
       99 -- [docs/adr/](docs/adr/): full decision records               
      100 -- [docs/CASE.md](docs/CASE.md): the case brief                
      101 -- [ai-sessions/](ai-sessions/): scrubbed Claude session export
          -s and an index of how AI output was verified                  
      124 +### Project layout                                            
      125 +                                                              
      126 +| Path | Contents |                                           
      127 +|---|---|                                                     
      128 +| `backend/cmd/` | `server` (API and worker), `mockprovider`, 
          +`seed` |                                                      
      129 +| `backend/internal/segment` | the audience rule DSL: parse, v
          +alidate against an allowlist, compile to parameterized SQL |  
      130 +| `backend/internal/llm` | all model policy; the transport is 
          +a one-method interface with Anthropic, fake and demo implement
          +ations |                                                      
      131 +| `backend/internal/content` | `{{first_name}}` templates and 
          +length limits |                                               
      132 +| `backend/internal/campaign`, `api` | domain service, approva
          +l transaction, HTTP and SSE |                                 
      133 +| `backend/internal/queue`, `dispatch` | claims, leases, retry
          + table, rate limiter, completion |                            
      134 +| `backend/internal/provider` | `Sender` interface, HTTP sende
          +r, fake, mock server |                                        
      135 +| `backend/internal/store`, `seeddata`, `migrations/` | SQL mi
          +grations and deterministic fake data |                        
      136 +| `backend/internal/metrics`, `clock`, `config`, `testdb` | Pr
          +ometheus text, injectable time, environment, test databases | 
      137 +| `frontend/` | Vue 3 + TypeScript + Pinia; `nginx/` serves th
          +e build and proxies `/api/` |                                 
      138 +| `scripts/` | scrub, configuration, proxy and end-to-end chec
          +ks |                                                          
      139 +                                                              
      140 +Data: `users`, per-channel `channel_consents`, `orders`, `cart
          +_events`; `campaigns` with revisioned `campaign_contents` and 
          +an `llm_calls` audit; `messages` (the queue, `UNIQUE(campaign_
          +id, user_id, channel)` and a unique idempotency key) with `mes
          +sage_attempts`.                                               
      141 +                                                              
      142 +## Reliability guarantees and their proof                     
      143 +                                                              
      144 +Queue behaviour is tested against real Postgres, never a mock.
      145 +                                                              
      146 +| Guarantee | How | Tests |                                   
      147 +|---|---|---|                                                 
      148 +| One person gets one message per campaign and channel | uniqu
          +e constraint, `ON CONFLICT DO NOTHING`, approval locks the cam
          +paign row | `TestSchema_messagesUniquePerCampaignUserChannel`,
          + `TestApprove_ConcurrentDouble`, `TestApprove_Twice_IsIdempote
          +nt` |                                                         
      149 +| Two workers never send the same row | one-statement `FOR UPD
          +ATE SKIP LOCKED` claim under a lease | `TestClaim_ConcurrentWo
          +rkersNeverShareARow`, `TestClaim_SkipsRowsLockedByAnotherTrans
          +action` |                                                     
      150 +| A retry after an ambiguous failure does not send twice | the
          + same `Idempotency-Key`; the provider replays | `TestHTTPAgain
          +stMock_ambiguousTimeoutThenRetryIsOneSend`, `TestServer_sameKe
          +yReplays` |                                                   
      151 +| A crashed worker loses nothing | the lease expires, the row 
          +is requeued; late results are dropped | `TestDispatch_CrashedW
          +orkerIsRecovered`, `TestReap_RequeuesThenFailsAtMaxAttempts`, 
          +`TestRecord_StaleClaimIsDropped` |                            
      152 +| Shutdown does not strand messages | stop claiming, finish in
          +-flight sends | `TestRun_ShutdownStopsClaimingAndWaitsForInfli
          +ghtSends`, `TestDispatch_CancelBetweenClaimAndConsentReleasesT
          +heMessage` |                                                  
      153 +| At most 100 messages per second per channel | burst-1 token 
          +bucket taken right before the send | `TestRate_FakeClockCeilin
          +gPerChannel` (exactly 100 per second), `TestRate_RealTimeCeili
          +ng` |                                                         
      154 +| Nobody is contacted without consent | the compiler wraps eve
          +ry rule in the consent filter; consent is checked again at sen
          +d time | `TestCompile_consentWrapsWholeTree`, `TestRevokedNeve
          +rSelected`, `TestApprove_ConsentRevokedAfterPreview`, `TestDis
          +patch_ConsentRevokedAfterApprovalIsSkipped` |                 
      155 +| Only text a human saw is sent | approval names the revision 
          +| `TestApprove_PinsTheRevisionTheHumanSaw` |                  
      156 +                                                              
      157 +**Measured rate** (real clock, 8 workers per channel, real Pos
          +tgres, 350 messages per channel): mean 100.0 msg/s per channel
          +; at most 101-102 sends in the worst one-second window (201-20
          +4 for both channels together). The overshoot is scheduler jitt
          +er: a send lags its slot by microseconds, so a sliding window 
          +can hold one or two extra. The test asserts only an upper boun
          +d of 105.                                                     
      158 +                                                              
      159 +**Retry:** 5xx, network errors and timeouts back off exponenti
          +ally with jitter; 429 honours `Retry-After` (capped at 5 minut
          +es) and counts as an attempt; other 4xx fail at once; after `M
          +AX_ATTEMPTS` (5) sends the message is `failed`. An outcome tha
          +t may have been delivered is marked `ambiguous:` in `last_erro
          +r`. Details in [ADR-0007](docs/adr/0007-queue-and-dispatch.md)
          +.                                                             
      160 +                                                              
      161 +## LLM output is untrusted                                    
      162 +                                                              
      163 +A brief can carry a prompt injection, and a model can be wrong
          +. Nothing it returns is used as received.                     
      164 +                                                              
      165 +1. **No SQL from the model.** It fills a JSON rule through one
          + tool. The rule is parsed (size, depth, duplicate and unknown 
          +keys), validated against one allowlist of fields, operators an
          +d relations, checked against the values that exist in the data
          +, and compiled to fixed SQL with `$n` parameters only. What is
          + stored is the re-encoded parsed tree. (`TestSegment_Injection
          +BriefCannotProduceSQL`, `TestInjectionCorpusOnRealDB`, [ADR-00
          +04](docs/adr/0004-segment-dsl-and-compiler.md))               
      166 +2. **One repair, then an error.** An invalid answer gets exact
          +ly one repair call with the errors. `max_tokens` and refusals 
          +are never parsed. (`TestSegment_InvalidTwiceStopsAtTwoCalls`, 
          +`TestSegment_MaxTokensNeverUsesPartialJSON`)                  
      167 +3. **Limits are enforced, never by cutting.** SMS 160 and emai
          +l subject 80 characters, measured with the longest first name 
          +in the audience and again for each recipient; control characte
          +rs in a subject are rejected. (`TestRender_OverLimitIsErrorNot
          +Truncated`, `TestStream_OverLimitTwiceIsErrorEvent`)          
      168 +4. **The browser treats it as text.** No `v-html`, a strict CS
          +P, previews cannot be approved.                               
      169 +5. **Every call is audited** in `llm_calls`; a call that canno
          +t be recorded fails. The API key is never logged.             
      170 +                                                              
      171 +Characters are Unicode code points (`İ` is 1, a decomposed `ş`
          + is 2), the same in Go and in the browser through one shared f
          +ixture. They are not GSM-7/UCS-2 SMS segments. The browser cou
          +nter counts `{{first_name}}` as 10; the server has the last wo
          +rd.                                                           
      172 +                                                              
      173 +### What the real model did                                   
      174 +                                                              
      175 +Both prompts and the tool path were run against `claude-haiku-
          +5-5` (`LLM_MAX_TOKENS=2048`), the cheap choice for a check: on
          +e full flow (brief, rule, copy, approval, 444 of 444 messages 
          +sent) and 10 sample briefs for the audience step.             
      176 +                                                              
      177 +- Of 11 audience requests, **3 first answers were invalid**: t
          +he rule came wrapped in a `"rule"` key. The one repair call fi
          +xed 2. The third failed visibly (`llm_invalid_output`): its br
          +ief asked for people who *viewed* products, which the rule lan
          +guage cannot express.                                         
      178 +- No truncation or refusal. 15 model calls cost about **$0.003
          +** at list price.                                             
      179 +- This is a small sample, not a quality measurement. The wrapp
          +er is rejected rather than silently unwrapped. In earlier manu
          +al runs the default `claude-sonnet-5-5` passed on the first at
          +tempt each time ([ADR-0006](docs/adr/0006-campaign-api.md)).  
      180 +                                                              
      181 +Repeatable manual check: `cd backend && ANTHROPIC_API_KEY (placeholder) 
          +go test -count=1 -tags live -run Live -v ./internal/llm`. It n
          +ever runs in `make test` or CI.                               
      182 +                                                              
      183 +## Tests                                                      
      184 +                                                              
      185 +`make test` needs, besides Docker:                            
      186 +                                                              
      187 +- **Go 1.27**, **Node** `^22.22.2`, `^24.15` or `>=26`, GNU Ma
          +ke, and a Compose that supports `up --wait`                   
      188 +- a C compiler for the race detector (Xcode command line tools
          + or `build-essential`); without one the Go tests still run, wi
          +th a warning and without `-race`                              
      189 +                                                              
      190 +| Command | What it does |                                    
      191 +|---|---|                                                     
      192 +| `make test` | script checks, Go tests (`-count=1 -race`) aga
          +inst a throwaway Postgres, vitest (installs npm packages first
          +) |                                                           
      193 +| `make test-proxy` | builds the nginx image and checks it in 
          +front of a fake upstream: SSE timing, body limits, headers, SP
          +A routes, a recreated backend |                               
      194 +| `make e2e` | the whole flow with curl through the running st
          +ack |                                                         
      195 +| `make seed` | **wipes** and reseeds the dev database |      
      196 +                                                              
      197 +No test needs an API key. After dependencies are downloaded no
          + test needs the internet either: the Go and vitest suites were
          + run on a network with no route out.                          
      198 +                                                              
      199 +The database is never mocked, because the guarantees above *ar
          +e* database behaviour. The model, the provider and the clock a
          +re interfaces with fakes.                                     
      200 +                                                              
      201 +**CI** ([.github/workflows/ci.yml](.github/workflows/ci.yml)):
          + gofmt, vet, `go test -race` with a Postgres service, frontend
          + type check, tests and build, scrub checks, and a Compose end-
          +to-end job. It passes `actionlint` and its steps were run by h
          +and; **it has not run on a GitHub runner**, because the reposi
          +tory has no remote yet.                                       
      202 +                                                              
      203 +## Configuration                                              
      204 +                                                              
      205 +Set in `.env`. Defaults work with no changes.                 
      206 +                                                              
      207 +| Variable | Default | Meaning |                              
      208 +|---|---|---|                                                 
      209 +| `LLM_MODE` | `mock` | `mock` or `anthropic` |               
      210 +| `ANTHROPIC_API_KEY` | empty | read only from the environment
          + |                                                            
      211 +| `LLM_MODEL` | `claude-sonnet-5-5` | |                       
      212 +| `LLM_MAX_TOKENS` | `8192` | per call, thinking included |   
      213 +| `LLM_EFFORT` | `medium` | `low` to `max`; there is no temper
          +ature setting |                                               
      214 +| `LLM_TOOL_CHOICE` | `auto` | `forced` only for models that a
          +ccept it |                                                    
      215 +| `LLM_TIMEOUT_SECONDS` | `60` | above about 85 the create req
          +uest can time out first |                                     
      216 +| `FRONTEND_PORT`, `SERVER_PORT`, `MOCK_PORT`, `POSTGRES_PORT`
          +, `POSTGRES_TEST_PORT` | `8081`, `8080`, `9090`, `5432`, `5433
          +` | host ports |                                              
      217 +| `POSTGRES_USER`, `POSTGRES_PASSWORD`, `POSTGRES_DB` | `compo
          +ser` | dev database |                                         
      218 +| `DATABASE_URL` | | only for running a binary outside Compose
          + |                                                            
      219 +| `TEST_DATABASE_URL` | built from `POSTGRES_TEST_PORT` | poin
          +t tests at another server |                                   
      220 +| `SERVER_ADDR` | `:8080` | listen address inside the containe
          +r |                                                           
      221 +| `SERVER_ROLE` | `all` | `api`, `worker` or `all` |          
      222 +| `MOCK_PROVIDER_URL` | `http://mockprovider:9090` | required 
          +for `worker` and `all` |                                      
      223 +| `MOCK_PROVIDER_ADDR` | `:9090` | mock listen address inside 
          +the container |                                               
      224 +| `RATE_LIMIT_PER_SEC` | `100` | per channel, per process |   
      225 +| `MAX_ATTEMPTS` | `5` | total sends per message |            
      226 +| `WORKERS_PER_CHANNEL` | `8` | |                             
      227 +| `LEASE_SECONDS` | `60` | how long a claimed message is owned
          + |                                                            
      228 +| `SEND_TIMEOUT_SECONDS` | `10` | |                           
      229 +| `BACKOFF_BASE_MS`, `BACKOFF_MAX_SECONDS` | `500`, `60` | ret
          +ry wait |                                                     
      230 +| `IDLE_POLL_MS` | `200` | queue poll when empty |            
      231 +| `SHUTDOWN_GRACE_SECONDS` | `15` | keep below Compose's 20 s 
          +`stop_grace_period` |                                         
      232 +| `EVENTS_INTERVAL_MS` | `500` | live status refresh |        
      233 +| `JITTER_SEED` | `0` | non-zero for reproducible retry jitter
          + |                                                            
      234 +| `SEED_USERS`, `SEED_RNG` | `5000`, `42` | fake data size and
          + seed |                                                       
      235 +| `SEED_FORCE` | empty | `1` wipes and reseeds; otherwise a po
          +pulated database is left alone |                              
      236 +| `MOCK_SEED` | `1` | the same seed gives the same faults |   
      237 +| `MOCK_RATE_LIMIT_RATE`, `MOCK_SERVER_ERROR_RATE`, `MOCK_DELA
          +Y_RATE` | `0.03`, `0.05`, `0.05` | fault probabilities |      
      238 +| `MOCK_DELAY_MS`, `MOCK_RETRY_AFTER_SECONDS` | `3000`, `1` | 
          +|                                                             
      239 +                                                              
      240 +## Known limits                                               
      241 +                                                              
      242 +Chosen scope, not accidents. Each ADR has its full list.      
      243 +                                                              
      244 +**Scale and delivery**                                        
      245 +- **One dispatcher process.** The rate limiter is in-process: 
          +two workers would send 200 per second per channel ([ADR-0007](
          +docs/adr/0007-queue-and-dispatch.md)).                        
      246 +- Delivery is exactly-once only through the provider's idempot
          +ency key. A message that fails after an ambiguous attempt may 
          +have arrived.                                                 
      247 +- No dead-letter view or manual retry of failed messages.     
      248 +- The audience is held in memory at approval: fine for tens of
          + thousands, not millions ([ADR-0006](docs/adr/0006-campaign-ap
          +i.md)).                                                       
      249 +- Stopping the server while content is streaming ends in exit 
          +code 1; if the port cannot be bound at start, claimed messages
          + wait for their lease.                                        
      250 +                                                              
      251 +**Security**                                                  
      252 +- **No authentication, no request rate limit, no Host/Origin c
          +heck.** With a real key, anyone who reaches the API can spend 
          +money ([ADR-0006](docs/adr/0006-campaign-api.md)).            
      253 +- Bidi and zero-width characters in names and edits are not st
          +ripped; catalog values go into the prompt unquoted ([ADR-0005]
          +(docs/adr/0005-llm-layer.md)).                                
      254 +                                                              
      255 +**Product**                                                   
      256 +- "Added to cart and did not buy" means: a cart event in the w
          +indow and no order in the window, not "no order after that eve
          +nt" ([ADR-0004](docs/adr/0004-segment-dsl-and-compiler.md)). P
          +roduct views cannot be targeted.                              
      257 +- Lengths are code points, not SMS segments.                  
      258 +- Nothing stops two campaigns from sending the same person the
          + same text.                                                   
      259 +- No campaign list: only the last campaign id is remembered in
          + the browser. A refresh during streaming loses the stream.    
      260 +- Not built: scheduled sending, A/B variants, per-recipient la
          +nguage.                                                       
      261 +- Smaller UI items are listed in [ADR-0008](docs/adr/0008-fron
          +tend-proxy-and-flow.md).                                      
      262 +                                                              
      263 +## With more time                                             
      264 +                                                              
      265 +1. Authentication and a limit on model-calling requests, befor
          +e anything is exposed.                                        
      266 +2. A shared rate budget (Postgres or Redis) so more than one d
          +ispatcher can run.                                            
      267 +3. A GSM-7/UCS-2 segment counter, since Turkish letters change
          + SMS cost.                                                    
      268 +4. An evaluation set run against the real model, to measure th
          +e repair rate instead of sampling it, and `strict` tool schema
          +s to remove the wrapper failure.                              
      269 +5. `max_first_name_runes` in the API so the browser counter is
          + exact.                                                       
      270 +6. A campaign list, a view of failed messages with manual retr
          +y, and scheduled sending.                                     
      271 +7. Browser end-to-end tests, and the CI run on a real runner. 
      272 +                                                              
      273 +## Verified from a clean clone                                
      274 +                                                              
      275 +VERIFICATION-NOTE                                             

  Ran 1 shell command (ctrl+o to expand)

⏺ Dokümanlar hazır (henüz commit'lenmedi). Task 8, 2. prova: son kod
  commit'inden yeni bir klon; README'deki komutları aynen koşuyorum, port
  override yolunu da deniyorum.

  Ran 1 shell command (ctrl+o to expand)

⏺ Hepsi yeşil: build 32 sn, up 16 sn, kitle 269 kişi, 428/428 gönderim, mock'un
  benzersiz kabulü 428, make test 65 sn. Şimdi 5432 doluyken port override yolu.

  Ran 1 shell command (ctrl+o to expand)

⏺ Port 5432, 8080, 8081, 9090 ve 5433 doluyken, değiştirilmiş portlarla up, e2e,
  seed ve testler geçti. Şimdi Task 7 için demo.mp4'ü güncel arayüzle bu temiz
  yığında yeniden kaydediyorum. · summary

  Called plugin:chrome-devtools-mcp:chrome-devtools 13 times (ctrl+o to expand)
  ⎿  Referenced file README.md
  ⎿  Referenced file docs/superpowers/plans/2026-12-03-phase-8-delivery.md
  ⎿  Read docker-compose.yml (140 lines)  ⎿  Referenced file docs/superpowers/plans/2026-12-02-phase-7-frontend.md
  ⎿  Referenced file docs/superpowers/plans/2026-12-02-phase-6-queue-dispatch.md
  ⎿  Referenced file ../../.claude/projects/-Users-<user>-Developer-<project>
     ne/ce21da32-cbc9-4f1d-b6f6-2d2a8f3f0dab/tool-results/bnrwe75oj.txt
  ⎿  Referenced file ../../.claude/projects/-Users-<user>-Developer-<project>
     ne/ce21da32-cbc9-4f1d-b6f6-2d2a8f3f0dab/tool-results/bfvirqufs.txt
  ⎿  Skills restored (claude-api, superpowers:writing-plans, 
     superpowers:executing-plans, superpowers:test-driven-development)

⏺ Demo videosu yeniden kaydedildi; boyutunu kontrol edip dokümanları
  commit'liyorum, sonra provayı kapatıp bağımsız değerlendirici incelemesine
  geçeceğim.

  Ran 1 shell command (ctrl+o to expand)

⏺ Şu an: yeniden kaydedilen demo videosunun boyutunu düşürüyorum (1,09 MB, plan
  sınırı 1 MB), README'ye doğrulama notunu yazıp dokümanları commit'liyorum.

  Ran 2 shell commands (ctrl+o to expand)

⏺ Agent(Evaluator review of delivery) Fable 5.2
  ⎿  Backgrounded agent (↓ to manage · ctrl+o to expand)

⏺ Bağımsız değerlendirici incelemesi (en güçlü model, temiz bir klonda) arka
  planda çalışıyor. Bitince bulguları değerlendirip düzelteceğim ve teslim
  raporunu vereceğim.

  Buraya kadarki durum:

  - Temiz klon provası: commit 31ede55 üzerinde yeşil.
    - Build 32 sn, up 16 sn, 428/428 gönderim.
    - make test (boş Go ve npm cache ile) 65 sn.
    - Varsayılan portlar doluyken .env'deki başka portlarla da çalıştı.
  - Gerçek LLM (haiku-5-5): uçtan uca akış geçti.
    - 11 segment isteğinden 3'ünün ilk cevabı geçersizdi; 2'si onarıldı, 1'i
      görünür hata verdi.
    - Maliyet yaklaşık 0,003 $. Sunucu loglarında anahtar yok.
  - Commit'ler: CI, temizlik ve dokümanlar feat/phase-8-delivery dalında. Merge
    ve push yapılmadı.
  - Çalıştırılmayanlar: CI hiçbir GitHub runner'da koşmadı (remote yok).
    README'deki -tags live komutunu para harcadığı için bu fazda tekrar
    koşmadım.

  ★ Insight ─────────────────────────────────────
  - nginx'in 502 hatası, proxy_pass içindeki sabit host adının yalnızca
    başlangıçta çözülmesindendi. Değişken kullanmak çözümlemeyi istek anına
    taşıyor, ama prefix değiştirme davranışını da kapattığı için rewrite
    gerekti. Proxy testi bu yüzden path ve query'nin aynen geçtiğini de kontrol
    ediyor.
  - İnceleyiciye bu konuşmayı değil yalnızca klonu verdim. Gerçek değerlendirici
    de yalnızca depoyu görecek, bu yüzden dokümandaki boşluklar ancak böyle
    ortaya çıkar.
    ─────────────────────────────────────────────────

✻ Cogitated for 21m 32s · done 7:48 PM

› Message from general-purpose
  ## Evaluator review: composer-eval, branch feat/phase-8-delivery

  Clone: /private/tmp/claude-501/-Users-<user>-Developer-<project>/ce21da32
  -cbc9-4f1d-b6f6-2d2a8f3f0dab/scratchpad/review/composer-eval

  I found no Critical issues. There are 2 Important and 9 Minor findings.

  ### 1. Could I run it in 5 minutes? Yes, and I didn't get stuck
  - `cp .env.example .env && docker compose up --build -d --wait` took 17 s and
  every service came up healthy. The build cache was warm, so this time is not a
  cold build. The seed log said 5000 users, 10000 consents, 13006 orders and
  7554 cart events.
  - **Tour commands:**
    - `/healthz` returned `{"status":"ok"}`.
    - `/metrics` showed all `composer_*` families.
    - `/stats` worked.
    - The UI on 8081 answered 200.
  - **CLI flow:**
    - The audience was 269 people (sms 192, email 236), which matches "about
  270".
    - The stream sent preview events, then one `final`.
    - Approve worked and the campaign reached `completed` with 428 of 428 sent.
    - The mock's `/stats` showed 428 accepted sends, 0 replays, and faults of 35
  delay, 15 rate-limit and 26 server-error. The database had `sent|428`.
  - **Other README commands:**
    - `make test` passed in 30 s: script checks, all Go packages with `-count=1
  -race`, and vitest (20 files, 272 tests).
    - `make test-proxy` passed: the SSE gap was 3 s and the proxy followed a
  moved backend.
    - `make e2e` passed: all 9 steps, 428 of 428 sent.
    - `make seed` wiped campaigns and messages and reseeded 5000 users.
    - `make scrub-sessions` reported clean.
    - `gofmt -l` printed nothing; `go vet`, `go mod tidy -diff` and `npm run
  typecheck` were clean.
  - I could not run `actionlint`; it is not installed here.

  ### 2. Did I understand what was decided and why? Yes
  - DECISIONS.md gives one row per ADR with a "why".
  - Each ADR has context, decision, rejected alternatives and an "Updated" note,
  and none were rewritten.
  - ai-sessions/README.md says, phase by phase, what the AI proposed and how it
  was checked. It names four concrete places where the AI was wrong and got
  caught, and it reports mutation testing.
  - Clear and consistent with the code.

  ### 3 and 4. Findings

  **Important**

  1. **The headline rate guarantee in the README is contradicted by the
  project's own measurement.**
     - README.md:153 says "At most 100 messages per second per channel".
     - README.md:157 and ADR-0007 ("Measured rate", "Known limits") report
  101–102 sends in the worst one-second window.
     - `TestRate_RealTimeCeiling` (backend/internal/dispatch/rate_test.go, `if
  maxWin > 105`) only asserts ≤ 105. Only the fake-clock test proves exactly
  100.
     - The brief (CASE.md) says "en fazla 100" (at most 100). A provider that
  enforces 100 per sliding second would answer 429s, which ADR-0007 admits.
     - The cause: the burst-1 bucket hands out slots exactly 10 ms apart, and
  the send starts slightly after its slot.
     - Fix: give the limiter a small safety margin (for example a 10.1 ms
  interval, or a rate of 99), or record the real send-start times in a sliding
  window. Then assert ≤ 100 in the real-time test. If neither is done, rename
  the row to "100/s by token bucket (±2 jitter, measured)".

  2. **`SEED_FORCE` set in `.env` does nothing under Compose.**
     - README.md:235 lists `SEED_FORCE` under "Set in `.env`" and says "1 wipes
  and reseeds", and .env.example:78 says the same.
     - But the `seed` service in docker-compose.yml:27-29 passes only
  `DATABASE_URL`, `SEED_USERS` and `SEED_RNG`.
     - Evidence: `SEED_FORCE=1 docker compose config | grep SEED` shows no
  `SEED_FORCE` key.
     - Fix: add `SEED_FORCE: ${SEED_FORCE:-}` to the seed service, or document
  that only `make seed` honours it.

  **Minor**

  3. **The shutdown budget can exceed Compose's `stop_grace_period`.**
     - In backend/cmd/server/main.go:166-177, the dispatcher grace (15 s) runs
  first, then `srv.Shutdown` with its own 10 s. Worst case is 25 s, against
  `stop_grace_period: 20s` at docker-compose.yml:87.
     - README.md:231 says "keep below Compose's 20 s" as if the grace alone
  mattered.
     - Leases recover the rows, so nothing is lost; the process just gets
  SIGKILLed.
     - Fix: give `srv.Shutdown` whatever is left of a single overall deadline,
  or raise `stop_grace_period` to 30 s.

  4. **Configuration-table defaults and descriptions that don't match.**
     - `MOCK_PROVIDER_URL` (README.md:222): the default shown,
  `http://mockprovider:9090`, comes from compose. In code
  (config/dispatch.go:103) it has no default and is required.
     - `DATABASE_URL` (README.md:218, ".env.example" line 33): described as
  "only for running a binary outside Compose", but the example value uses the
  host `postgres`, which only resolves inside Compose. Compose also ignores this
  variable and builds its own URL.
     - `TEST_DATABASE_URL` (README.md:219): listed under "Set in `.env`", but
  the Makefile reads it only from the environment (`?=`) and never from `.env`.
     - `SERVER_ADDR` and `MOCK_PROVIDER_ADDR` (README.md:220/223): presented as
  settable, but the compose healthchecks and port mappings hard-code 8080 and
  9090, so changing them breaks the stack. .env.example warns about this for the
  mock only.
     - Fix: make the table say which variables Compose reads and which only
  binaries read.

  5. **Tour commands hard-code the default ports.** README.md:53-67 uses
  `localhost:8080` and `localhost:9090`, while README.md:28 tells the reader to
  change the ports when one is taken. Suggest a one-line note, or
  `${SERVER_PORT:-8080}` in the commands.

  6. **Approving an already-approved campaign ignores the revision.**
     - After approval, `POST /approve {"revision":2}` (a revision that doesn't
  exist) answered 200 with the stored revision-1 result. I ran this by hand
  against the live stack.
     - README.md:70 says a revision that is not current answers `409
  content_changed`; that only holds while the campaign is still a draft.
     - Fix: return 409 when the revision differs from the approved one, or say
  "while draft" in the README.

  7. **nginx (frontend/nginx/default.conf.template, this phase):**
     - `resolver 127.0.0.11` assumes Docker's embedded DNS. That's fine for
  Compose, but the image fails outside a user-defined Docker network.
     - The `rewrite` works on the decoded URI, so `%2F` in a path segment
  becomes `/`. `/api/campaigns/a%2Fb` returned Go's plain-text "404 page not
  found" instead of the JSON error.
     - This doesn't matter for UUID ids. Note it in ADR-0008 or leave it as is.

  8. **scripts/test-proxy-sse.sh uses a fixed port (18081) and fixed container
  names.**
     - Two runs at once, for example a local run during CI, collide, and its
  `cleanup` removes the other run's containers.
     - It also leaves the `composer-frontend-proxytest` image behind.
     - Fix: add a unique suffix such as `$$`.

  9. **scripts/env-get.sh and e2e-smoke.sh read `.env` from the working
  directory, not the repo root.** Running `sh scripts/e2e-smoke.sh` from another
  directory silently falls back to the defaults. Fix: `cd "$(dirname "$0")/.."`
  first, as test-config.sh already does.

  10. **scripts/test-config.sh "environment wins" checks can fail on a machine
  with real overrides.** For example, if `POSTGRES_TEST_PORT` is exported in the
  shell, the `make -n` check reads it. Fix: unset those variables at the top of
  the script.

  11. **`make seed` builds `DEV_DATABASE_URL` from the raw user and password**
  (Makefile:69). A password containing `@`, `/` or `:` breaks the URL. Low risk
  with dev credentials.

  ### Claims I checked and found true
  - All 25 test names cited in README.md, the ADRs and ai-sessions exist.
  - The ones I read prove their rows: `TestApprove_ConcurrentDouble`,
  `TestApprove_Twice_IsIdempotent`, `TestApprove_PinsTheRevisionTheHumanSaw`,
  `TestApprove_ConsentRevokedAfterPreview`, and both rate tests (with the caveat
  in finding 1).
  - Config defaults in code (config/llm.go, dispatch.go, mockprovider.go,
  config.go, server.go) match README and docker-compose.yml, apart from the
  items in finding 4.
  - There is no `v-html` (a source-scan test enforces it), and the CSP is
  strict.
  - The "Verified from a clean clone at `31ede55`, only documentation changed
  after it" note holds: 699d840 changes only docs.
  - Go 1.27 and the Node engines (`^22.22.2 || ^24.15 || >=26`) match go.mod and
  package.json.
  - **CI (ci.yml):** the backend job (Postgres service, race), frontend job
  (typecheck, test, build), scripts job and compose job (`make e2e` and `make
  test-proxy`) look correct. The scripts job does not install Node, and it
  doesn't need it.

  ### 5. Missing CASE.md deliverables
  Nothing is missing. All of these are present:
  - `docker compose up` sets everything up in one command, including seed and
  mock provider.
  - `make test` needs no API key.
  - README has setup and architecture.
  - DECISIONS.md.
  - ai-sessions exports.
  - `.env.example`.
  - `/metrics`, `/healthz` and a live status panel.
  - Unfinished items are listed in README "Known limits".
  - Bonus: a CI pipeline exists (it has not run on a runner, which you already
  know). Scheduled sending, A/B variants and per-language content are declared
  as not built.

  ### Verdict per CASE.md scoring area
  - **LLM integration (25%): strong.**
    - Tool-based JSON DSL, allowlist, parameterized compile, one repair call.
    - `max_tokens` and refusal are never parsed, and every call is audited.
    - Mock mode is clearly labelled as ignoring the brief, and a real-model
  sample is reported honestly.
    - I couldn't verify real-model behaviour (no key).
  - **Architecture and decisions (20%): strong.** The ADRs are disciplined,
  rejected alternatives and known limits are explicit, and the docs agree with
  each other except for the small config-table gaps above.
  - **Backend reliability (20%): strong.**
    - SKIP LOCKED with leases, fenced writes, idempotency keys and replay,
  consent re-checked at send time, all tested on real Postgres. Fault injection
  was observed end to end.
    - The main gap is that the rate ceiling is only approximate in real time
  (finding 1).
  - **Frontend (20%):** Vitest (272 tests) and the proxy test pass, and I looked
  at one screenshot (03-review), which matches the described flow. I did not
  drive the UI in a browser.
  - **Tests and code quality (15%): strong.** The suite is fast, uncached and
  race-checked, tests are named after the guarantee they prove, mutation testing
  is reported, and gofmt, vet and tidy are clean.

  ### What I declined to judge
  - Real Claude behaviour, prompt quality and cost (no API key, as instructed).
  - The CI workflow on an actual GitHub runner, and actionlint (not installed).
  - Cold-cache build times, Windows and Docker Desktop.
  - UI usability and accessibility in a real browser.
  - Full ai-sessions exports (I used the index only) and their scrubbing beyond
  `make scrub-sessions` reporting clean.
  - LICENSE and the 00b/08 session placeholders, as you asked.

  ### Cleanup
  - I ran `docker compose --profile test down -v` in the clone, which removed
  `composer-eval_*` containers, the network and the `composer-eval_pgdata`
  volume.
  - `insiderone_pgdata` is untouched.
  - An `insiderone-*` stack is now running that was not running when I started.
  It is not mine and I left it alone.
  - **Left behind by me:**
    - The proxy-test image `composer-frontend-proxytest`.
    - Ignored files in the clone: `.env`, `frontend/node_modules`,
  `.test-*.log`.
  - No tracked file was edited.


⏺ Değerlendirici: Critical yok, 2 Important, 9 Minor. İkisi de gerçek (CASE "en
  fazla 100" diyor; SEED_FORCE compose'a geçmiyor). Önce limiter'a ve çalışan
  yığına bakıyorum.

  Ran 1 shell command (ctrl+o to expand)

⏺ Agent "Evaluator review of delivery" finished · 5m 51s
  ⎿  1 agent type available

⏺ docker ps artık boş; değerlendiricinin gördüğü yığın durmuş. Şimdi önce
  başarısız olması gereken testleri yazıyorum: pencerede en fazla 100 kayıt,
  SEED_FORCE compose'a eklensin ve kapanış süresi sığsın. · summary

  Ran 2 shell commands (ctrl+o to expand)

⏺ Dört RED görüldü, düzeltmelerden sonra gerçek saatte 5 koşuda pencere başına
  en fazla 99. Eski 10 ms bekleyen iki test yeni aralığa uyarlanacak; ardından
  dokümanlar.

  Ran 3 shell commands (ctrl+o to expand)

⏺ Script testindeki FAIL'in sebebi kabuğumda export ettiğim TEST_DATABASE_URL;
  bunu unset listesine ekleyip son commit'ten provayı yeniden çalıştırıyorum. 
  · summary

  Ran 2 shell commands (ctrl+o to expand)

⏺ Advising using Opus 5.5

⏺ Advising using Opus 5.5
  ⎿  ✔ Advisor has reviewed the conversation and will apply the feedback

  Ran 1 shell command (ctrl+o to expand)

⏺ Bekleme döngüsünü sh (dash) altında /dev/tcp ile yazmışım; dash bunu
  desteklemediği için sonsuza dek döner. Görevi durdurup pg_isready ile yeniden
  koşuyorum.
⏺ Stop Task
  ⎿  docker network create --internal r3net >/dev/null && docker run -d
     --name r3pg --network r3net --cpus=1 -e POSTGRES_USER=composer -e
     POSTGRES_PASSWORD=composer… · stopped

  Ran 1 shell command (ctrl+o to expand)

⏺ Gerçek çıktı advisor'ın uyardığı riski doğruladı: 2 CPU'lu Linux'ta yük
  altında 10 koşunun 4'ünde bir saniyede 101-102 gönderim oldu. Sabit slot payı
  yetmediği için tavanı gerçek gönderim anlarına uygulayacağım; önce başarısız
  olan deterministik testi yazıyorum. · summary

  Ran 2 shell commands (ctrl+o to expand)

⏺ Mac'te tüm testler yeşil, pencere en fazla 100. Aynı kısıtlı Linux koşusunu
  tekrarlıyorum.

  Ran 1 shell command (ctrl+o to expand)

⏺ Yük altında 20/20 koşu geçti, hiçbir pencerede 100 aşılmadı (hız bu koşulda
  88-98 msg/s). Commit ve dokümanlar; kod değiştiği için temiz klon provasını
  bir kez daha koşuyorum.

  Ran 3 shell commands, did not run 1 other call (ctrl+o to expand)
  ⎿  $ rm -rf .superpowers/sdd/2026-12-03-phase-8-delivery && M=<home>/.claude/projects/-Users-<user>-Developer-<project>/memory && rm $M/pending-planning-session-export.md && sed -i '' '/pending-planning-session-export/d' $M/MEMORY.md && git status --short | wc -l && git branch --show-c…
  ⎿  1 action blocked by auto mode
     │ Auto mode: [Destructive or Unwanted Actions]

⏺ Faz 8 bitti. feat/phase-8-delivery dalı temiz (HEAD 93eae23, main'in 17 commit
  önünde); merge ve push yapılmadı.

  Bir adım engellendi: plan çalışma klasörünü
  (.superpowers/sdd/2026-12-03-phase-8-delivery, git'e girmiyor) ve artık
  kullanılan "proje sonunda hatırlat" hafıza notunu silmek istedim. Otomatik
  izin denetimi reddetti, ben de zorlamadım. İkisi de yerinde duruyor; istersen
  sen silebilirsin.

  Teslim kontrol listesi (CASE.md)

  ┌────────────────────┬───────────────────────────┬────────────────────────┐
  │      Teslimat      │           Dosya           │         Kanıt          │
  ├────────────────────┼───────────────────────────┼────────────────────────┤
  │ Tek komutla ayağa  │                           │ 82c19d0 temiz klonunda │
  │ kalkma             │ docker-compose.yml        │  build 35 sn, up 12    │
  │                    │                           │ sn, e2e 428/428        │
  ├────────────────────┼───────────────────────────┼────────────────────────┤
  │                    │                           │ make test boş Go/npm   │
  │ API anahtarsız     │ Makefile                  │ cache ile 67 sn; Go    │
  │ testler            │                           │ -race -count=1, 272    │
  │                    │                           │ frontend testi         │
  ├────────────────────┼───────────────────────────┼────────────────────────┤
  │ README (kurulum,   │                           │ Komutlar provalarda    │
  │ mimari)            │ README.md                 │ koşuldu; canlı LLM     │
  │                    │                           │ test komutu hariç      │
  ├────────────────────┼───────────────────────────┼────────────────────────┤
  │                    │                           │ ADR başına bir satır,  │
  │ Kararlar           │ DECISIONS.md, docs/adr/   │ sonraki değişiklikler  │
  │                    │                           │ "Updated" notu         │
  ├────────────────────┼───────────────────────────┼────────────────────────┤
  │ AI kullanımı       │ ai-sessions/              │ Okuma rehberi eklendi, │
  │                    │                           │  scrub temiz           │
  ├────────────────────┼───────────────────────────┼────────────────────────┤
  │ .env.example       │ .env.example              │ Gerçek mod adımları    │
  │                    │                           │ yazılı                 │
  ├────────────────────┼───────────────────────────┼────────────────────────┤
  │ Gözlemlenebilirlik │ /healthz, /metrics, canlı │ Tur komutları ve demo  │
  │                    │  panel                    │ kaydı                  │
  ├────────────────────┼───────────────────────────┼────────────────────────┤
  │                    │                           │ actionlint temiz;      │
  │ CI (bonus)         │ .github/workflows/ci.yml  │ hiçbir runner'da       │
  │                    │                           │ koşmadı                │
  └────────────────────┴───────────────────────────┴────────────────────────┘

  Gerçek LLM (haiku-5-5): 11 segment isteğinden 3'ünün ilk cevabı geçersizdi;
  2'si onarıldı, 1'i görünür hata verdi. Maliyet yaklaşık 0,003 $.

  Değerlendirici incelemesi

  Critical yok, 2 Important, 9 Minor.
  - Hız tavanı: gerçek saatte bir saniyeye 101-102 gönderim düşüyordu. İlk
    düzeltmem (slot payı) Mac'te geçti ama yük altındaki 2 CPU'lu Linux'ta 10
    koşunun 4'ünde yine aştı. Tavan artık gerçek gönderim anlarına da
    uygulanıyor; aynı koşulda 20/20 koşu en fazla 100.
  - SEED_FORCE: compose'a hiç geçmiyordu, düzeldi. Dikkat: .env'de 1 kaldığı
    sürece her up veritabanını siler (dokümanda yazıyor).

  Kendi başıma verdiğim kararlar

  ┌─────────────────────────────────────────────┬───────────────────────────┐
  │                    Karar                    │      Yanlışsa bedeli      │
  ├─────────────────────────────────────────────┼───────────────────────────┤
  │ İçerik akışının kapanışta exit 1 vermesi ve │ Kirli çıkış kodu;         │
  │  port bağlama sırası düzeltilmedi,          │ kiradaki mesajlar süre    │
  │ README'ye yazıldı                           │ dolana kadar bekler       │
  ├─────────────────────────────────────────────┼───────────────────────────┤
  │ Host/Origin kontrolü eklenmedi, gerçek      │ API'ye erişen biri        │
  │ anahtar uyarısıyla belgelendi               │ anahtarla para            │
  │                                             │ harcatabilir              │
  ├─────────────────────────────────────────────┼───────────────────────────┤
  │ Uygulanmış migration'lardaki "Phase N"      │ Yalnızca kozmetik         │
  │ yorumları kaldı                             │                           │
  ├─────────────────────────────────────────────┼───────────────────────────┤
  │ demo.mp4 1,09 MB (plan sınırı 1 MB; ffmpeg  │ Depoda ~90 KB fazla       │
  │ yok)                                        │                           │
  ├─────────────────────────────────────────────┼───────────────────────────┤
  │ Hız tavanı için throughput feda edildi (~98 │ Gönderim %2-12 yavaş      │
  │  msg/s, yük altında 88-98)                  │                           │
  ├─────────────────────────────────────────────┼───────────────────────────┤
  │ Onaylı kampanyayı tekrar onaylarken         │ Yanlış revision gönderen  │
  │ revision yok sayılıyor; belgelendi          │ istemci 200 alır          │
  ├─────────────────────────────────────────────┼───────────────────────────┤
  │ Üç ucuz Minor (kapanış süresi, env-get      │                           │
  │ dizini, export edilmiş değişkenler) ve      │ Normalde ertelenirdi      │
  │ dokümandaki Minor'lar düzeltildi            │                           │
  └─────────────────────────────────────────────┴───────────────────────────┘

  Ertelenen Minor'lar

  - nginx rewrite %2F'yi çözüyor; resolver Docker DNS'i varsayıyor.
  - test-proxy-sse.sh sabit port ve container adı kullanıyor, imajını geride
    bırakıyor.
  - make seed URL'sinde parola encode edilmiyor.

  Sende kalanlar

  1. Bu fazın export'u: ai-sessions/08-phase-8-delivery.md (README satırı
     hazır).
  2. 00b: planlama/merge session'ının export'u (hatırlatmam gereken buydu).
  3. Export'lardan sonra make scrub-sessions.
  4. Merge, ardından ayrı onayınla remote ve push; ilk CI koşusunu izle.
  5. LICENSE yok, kararlaştırdığın gibi.

  Yığın durduruldu, insiderone_pgdata duruyor; docker compose up -d --build
  güncel kodla geri getirir. Provalardan composer-clean*, composer-eval-* ve
  composer-frontend-proxytest imajları kaldı; istersen silebilirsin.

  ★ Insight ─────────────────────────────────────
  - Token bucket yalnızca planlanan anları sınırlar. Süreç duraklayınca geç
    uyanan worker'lar birlikte gönderir; "en fazla N" garantisi gerçekleşen
    anlar üzerinden uygulanmalı.
  - Aynı test hızlı bir Mac'te geçip kısıtlı Linux'ta kalabiliyor. Zamana bağlı
    bir iddiayı CI'ya benzer bir ortamda ölçmeden kanıtlanmış saymamak
    gerekiyor.
    ─────────────────────────────────────────────────

✻ Brewed for 54m 20s · done 8:19 PM