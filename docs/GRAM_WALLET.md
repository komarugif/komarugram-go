# Gram Wallet (Money): что это и как его переносить

Отдельное исследование — не про сравнение с tdesktop, а про встроенный
кошелёк Telegram: что это, как он устроен внутри у всех официальных
клиентов, поддерживают ли его веб-версии и что значило бы перенести его в
KomaruGram-Go. Составлен в декабре 2026 года по ветке `docs-research`;
эталон — Telegram Desktop 7.3.1 (клон в `tdesktop/`), живой код движка —
[i582/wallet-engine](https://github.com/i582/wallet-engine) (пин tdesktop:
`e59e0d8`, рядом с релизом v0.0.7), веб-версии — исходники WebK
([morethanwords/tweb](https://github.com/morethanwords/tweb)) и WebA
([Ajaxy/telegram-tt](https://github.com/Ajaxy/telegram-tt)).

Как и в `ARE_WE_TDESKTOP_YET.md`: это не план и не обещание. Всё, что
написано про чужой код, проверено по его исходникам; всё, что не
проверялось вживую (на настоящем аккаунте с включённым кошельком),
помечено как непроверенное. У нас кошелька нет вовсе, так что «вживую»
здесь — только через мейнтейнера.

## Ответ вкратце

- **Что это.** «Money» — нативный некастодиальный кошелёк на TON,
  встроенный во все клиенты Telegram: пункт меню, отдельная панель,
  переводы прямо в чатах, NFT-коллекционные предметы (usernames, номера,
  уникальные подарки), TON Connect, покупка крипты и облачный бэкап
  ключа. Смарт-контракт `WalletTg`, сабвкошелёк `0x7FFF7F11`, переводы
  без комиссии (gasless, 5 в день за счёт Telegram).
- **Как работает.** Вся криптография и протокол TON живут в одном
  движке — открытой Rust-библиотеке `wallet-engine` (MIT/Apache-2.0,
  автор «TON Core»), которую каждый клиент встраивает: tdesktop — через
  C++-биндинги, Android — через собственный JNI-шим, WebK — **в виде
  WebAssembly**, iOS — через Swift. Движок сам не ходит в сеть:
  клиент-хост подсовывает ему три колбэка (защищённые секреты, журнал,
  HTTP), а HTTP-запросы к Toncenter движок формирует как обычные HTTPS,
  которые клиент несёт через MTProto (`toncenter.performApiRequest`).
- **Поддерживают ли веб-версии.** Да, обе — и по-разному, что нам и
  нужно: WebK запускает тот же `wallet-engine` в WASM прямо в браузере,
  WebA переписала нужный кусок протокола на чистом TypeScript без
  движка. Гипотеза про «нативную возню в изолированном WASM-окружении»
  подтверждается upstream-практикой буквально: один из официальных
  клиентов так и живёт.
- **Можно ли перенести к нам.** Да, и дешевле, чем кажется: слой TL
  (`wallet.*` — 25 методов, `toncenter.*` — 2, 5 обновлений) уже
  сгенерирован в gotd v0.166.1 (layer 233; наш v0.162.0 — layer 229,
  без кошелька). Просмотр кошелька не требует криптографии вообще —
  это чтение тех же методов MTProto. Подпись переводов — та точка, где
  нужно выбирать: WASM-движок или порт протокола на Go. Ниже — карта
  обоих путей и пофазный план.

## 1. Что такое Money / Gram Wallet

Названий четыре, и их стоит сразу развести:

- **Money** — пункт главного меню в клиентах (у tdesktop 7.3.0 вся
  заметка о релизе — одна строка «- Money.»). Это встроенный кошелёк.
- **Gram Wallet** — отдельное приложение (`io.gramwallet.app`),
  сделанное вместе с командой MyTonWallet, мультичейн (TON, Ethereum,
  Solana, TRON, BNB, Base…). Оно не то же самое, что встроенное Money,
  но ядро и семантика у них общие.
- **Gram** — сам токен: Toncoin переименован в Gram в 2026 году.
- **Walt** — старый `@wallet` под новым именем. Бот начинался как
  «Кошелёк» (Wallet), но со временем стал централизованной
  криптобиржей — кастодиальная модель, на которую его когда-то
  вынудило законодательство США, — и имя перестало соответствовать
  сути. Команда Telegram переименовала его в Walt, а имя Wallet
  закрепила за настоящим децентрализованным кошельком Gram Wallet,
  который подконтролен команде Telegram и сообществу TON, а не одной
  бирже. Отсюда и «Walt» в `wallet.getExistingWaltBalance` — это не
  опечатка, а имя бота.

Ключевые свойства встроенного кошелька (по [документации
TON](https://docs.ton.org/onboarding/wallet-apps/telegram) и коду):

- **Некастодиальный.** Ключ — Ed25519 — принадлежит пользователю;
  фраза восстановления показывается в интерфейсе («Keys & Backup» →
  «Show Recovery Phrase») и импортируется в совместимые кошельки.
- **Контракт `WalletTg`.** Workchain 0, сабвкошелёк `0x7FFF7F11`.
  Улучшения контракта валидируют голосованием валидаторов (больше 75%
  веса), Telegram их пройти не может — это прямо в доке.
- **Переводы без комиссии.** Пять бесплатных переводов в день: Telegram
  платит за газ (gasless-запросы через релеер, отдельное поле
  `data_gasless` рядом с обычной подписанной посылкой).
- **Ротация ключа без смены адреса.** Формат фразы — 24 слова:
  слова 1–12 якорят адрес, 13–24 — подписной ключ. Ротация меняет
  вторую дюжину; адрес остаётся. История ротаций видна on-chain
  (`change_wallet_key` в Toncenter v3), поэтому старые фразы
  восстанавливают адрес, но не контроль.
- **Шифрованные комментарии к переводам.** Оn-chain опкод
  `0x2167da4b`: тело сообщения — BOC с ECDH-зашифрованным текстом.
  Расшифровка возможна и для ключей, заменённых ротацией (движок
  хранит историю ключей и перебирает кандидатов).
- **Коллекционные предметы.** Usernames, номера каналов и уникальные
  подарки (Star Gifts) живут на TON как NFT; tdesktop 7.3.2 умеет
  переносить подарки «на карту Money» и обратно, и рисует их в чатах.
- **TON Connect.** Подключения к dApp синхронизируются между
  устройствами через сервер (`wallet.tonConnect*`): повторного
  QR-сканирования на каждом устройстве не нужно.
- **Облачный бэкап.** Ключ режется на три части, каждая едет в свой
  дата-центр (три континента), шифруется ECDH с публичным ключом
  держателя-DC (`wallet.getBackupHolderDcs` → `wallet.exportSecretPhrase`
  → `wallet.fetchEncryptedSecretPhrasePart` с каждого DC). Сборка — на
  устройстве. Бэкап можно выключить; вместе с ним показывается фраза.
- **Покупка крипты (onramp)** и **живые курсы валют** (`currencyRate`,
  `payments.currencyRates`; метод `wallet.getExistingWaltBalance`
  показывает баланс в старом боте Walt — см. имена выше).

История в одну таблицу:

| Год | Событие |
|---|---|
| 2019 | TON Wallet от Telegram (тонлиб, тестнет) — остановлен после иска SEC |
| 2023 | `@wallet` — кастодиальный бот/мини-апп Wallet Pay |
| 2025 | Неканальный TON Wallet с раздельным ключом (аккаунт + e-mail) выкачен на 87 млн пользователей в США |
| 21.07.2025 | Дуров анонсирует нативный некастодиальный Gram-кошелёк «в каждом приложении Telegram» |
| 2026 | Gram Wallet как отдельное приложение (с командой MyTonWallet); токен Toncoin переименован в Gram |
| 2026 | `@wallet` стал централизованной биржей и переименован в **Walt**; имя Wallet закреплено за новым децентрализованным кошельком |
| авг. 2026 | Движок `wallet-engine` открыт (репозиторий создан 14.08, релизы v0.0.1–v0.0.7 за 6 недель) |
| 09.10.2026 | tdesktop 7.3.0 — «Money» в меню; 7.3.2 — перенос уникальных подарков |

## 2. Как устроен движок

### 2.1. `wallet-engine`

Репозиторий [i582/wallet-engine](https://github.com/i582/wallet-engine):
Rust, двойная лицензия MIT/Apache-2.0, автор «TON Core». Крейт собирается
как `rlib` + `staticlib` + `cdylib`; зависимости — Ed25519/curve25519
(dalek), AES, PBKDF2, SHA-2, `serde`, zeroize и **вендореный** TON-крейт
`ton` (Sild, v0.1.3) для BOC/адресов; рядом два своих крейта
`ton-connect-core`/`ton-connect-client`. Код написан под очень строгие
линты (запрещены `unwrap`, `expect`, `panic`, арифметика без перепроверок)
и под размер (`opt-level = "z"`, `panic = "abort"`).

Что движок умеет (из README): создание/импорт кошелька, защита фразы
платформенным хранилищем, парсинг и валидация адресов и `ton://transfer/`
ссылок, балансы и обогащённая история, догрузка страниц истории,
резолв `.ton`-записей, шифрованные комментарии (включая расшифровку
комментариев под заменёнными ротацией ключами), ротация подписного ключа,
подпись и отправка переводов, TON Connect (`ton_proof`, транзакции),
иммутабельные снапшоты состояния, отмена активных операций. Mainnet и
testnet.

Важно для нас: **движок пре-1.0 и быстро меняется** — 7 релизов за
полтора месяца. tdesktop пинит конкретный коммит (`e59e0d8`) и несёт
свой поверх (патч `wallet-engine.patch` в build-репозитории tdesktop);
WebK ходит за свежим релизом скриптом `update-wallet-engine.mjs`;
Android берёт движок сабмодулем.

### 2.2. Контракт с хостом

Движок не делает ничего сам — всё внешнее приходит через колбэки.
Весь контракт хоста — шесть асинхронных функций
(`src/engine/host.rs`, `WalletPlatformHost`, foreign-интерфейс uniffi):

| Колбэк | Что даёт | Чем был бы у нас |
|---|---|---|
| `read_protected_secret` | прочитать секрет после авторизации пользователя | `internal/messenger/security` (TPM/Keychain) + `securedb` |
| `store_protected_secret` | положить секрет под ссылку | то же + политика «требуется присутствие пользователя» |
| `delete_protected_secret` | удалить секрет | то же |
| `load_journal` | текущая запись журнала по ключу | SQLite (аккаунтовая база) |
| `compare_exchange_journal` | CAS-замена записи в одной транзакции | SQLite-транзакция |

HTTP вынесен отдельно, в «statusless host»: движок формирует запросы
как будто ходит по обычному HTTPS на `https://toncenter.com/api/v2/...`
и `/api/v3/...`, а хост сам решает, как их донести. Все официальные
клиенты несут их через MTProto: `toncenter.performApiRequest` принимает
метод (GET/POST), endpoint, query и payload и отвечает телом Toncenter
как `DataJSON`. Единственное исключение — отправка подписанной посылки
(`sendBoc` в `/api/v2/jsonRPC`): её хост обязан перехватить и отправить
как `wallet.sendTransfer` (ниже), потому что только сервер знает про
gasless-альтернативу и квоту.

Осознанное отличие клиента от официальных: если MTProto-прокси не
смог (любая его ошибка), запрос на чтение повторяется напрямую по
HTTPS с машины пользователя (только чтения и беззнаковая эмуляция;
отправка перехватывается всегда). Это решение мейнтейнера: прямые
запросы связывают адрес машины с адресами кошелька и получателя,
чего официальные клиенты не допускают, — но пока прямые запросы
считаются приемлемыми, кошелёк не теряет работоспособность из-за
ошибки прокси. Когда прямые запросы станут недопустимыми, фолбек
убирается — место одно: `MainnetReadProvider.Perform`
(`wallet/chat_transfer.go`), и комментарий на нём говорит то же.

Дизайн в точности повторяет наш `wasmmodule`-принцип: небезопасную
«нативную возню» вынести в изолированный модуль, а сеть, хранилище и
секреты оставить у хоста.

### 2.3. Обвязки у клиентов — три прецедента

| Клиент | Обвязка | Где смотреть |
|---|---|---|
| tdesktop 7.3.x | C++20 через `uniffi-bindgen-cpp` (NordSecurity), патч поверх пина движка | `Telegram/build/prepare/prepare.py`, stage `wallet-engine`; `SourceFiles/wallet/wallet_engine.cpp` |
| Android (официальный) | сабмодуль движка + собственный JNI-крейт `gram-wallet` («public API движка, без внутренних деталей») | `TMessagesProj/jni/gram-wallet`, `build_wallet_engine.sh` |
| WebK | **WASM**: `wasm-bindgen` (таргет `web`), TS-пакет `@ton/wallet-engine`, браузерный HTTP-хост, журнал в IndexedDB | `src/lib/wallet/engineHost.ts` |
| iOS | Swift/uniffi (движок тот же; патчи отслеживает сообщество) | — |

Четвёртый «прецедент» — его отсутствие: **WebA движок не использует
вообще**, о нём ниже.

### 2.4. Хранилище ключей у tdesktop

`SourceFiles/wallet/wallet_vault.*`: AES-GCM (ключ 32 байта, nonce 12,
тег 16, соль 32), ключи выводятся HKDF. Четыре «рода» хранилища:
`Passcode` (пароль приложения), `Open` (незапертое), `TouchId` (Secure
Enclave: блоб ключа + ECIES-запечатанный ключ обвязки), `WindowsHello`
(credential id + подписанный челлендж; ключ обвязки — HKDF от подписи).
Буферы с ключами — `SecureBytes`, копируются только явно и стираются
`OPENSSL_cleanse`; ключ удерживается в памяти 15 минут
(`kVaultRetention`). Пины защищаются/проверяются асинхронно на
отдельном worker-е (`wallet_engine.cpp`), запись хранилища
атрибутируется конкретному вызову, чтобы неудавшийся вызов стёр только
своё. Для нас это готовая спецификация того, как кошелёк должен лечь
на `security` + `securedb` — вплоть до того, что у нас уже есть
TPM-запечатанный ключ и шифрованная SQLite.

### 2.5. Серверная сторона: слой TL

Появилось в layer 230; актуальная схема tdesktop — layer 230, gotd
v0.166.1 — layer 233.

**Методы (27):**

- `toncenter.performApiRequest#8d7bdd61` — прокси произвольного
  HTTP-запроса к Toncenter (endpoint/query/payload → `DataJSON`).
- `toncenter.getStreamingUrl#cdaf63c7` — WebSocket для живых обновлений
  баланса/истории/коллекционных (tdesktop: `wallet_stream.cpp`,
  состояния Idle→Acquiring→Connecting→Live→Backoff).
- `wallet.getState` — `walletStateEmpty(creating?)` или
  `walletState(backup_enabled, can_export_phrase, can_enable_backup,
  address, public_key, balance)`.
- `wallet.getUserAddresses` — адреса юзеров (для переводов «на
  человека», а не на адрес), `walletUserAddress(user_id?, address,
  public_key)`.
- `wallet.getTransactions` / `getTransactionsByIDs` /
  `getTransactionsByMsgHash` — история: `walletTransaction(incoming,
  gasless, failed, key_change, comment_encrypted; id, amount, fee, date,
  comment?, tx_hash?, nft?)` с пиром-юзером/адресом/onramp-провайдером.
- `wallet.sendTransfer` — `data_normal:bytes, data_gasless?:bytes,
  user_id:InputUser, random_id:long → Updates`. Подписанная посылка
  несётся **на сервер**, а не в блокчейн напрямую: сервер рассылает её
  сам (или gasless-альтернативу через релеера) и возвращает квитанцию.
  Ограничение размера одного поля data — одинаково захардкожено в
  tdesktop и Android (WebA комментирует это в `config.ts`).
- `wallet.getGaslessInfo` — квота gasless.
- `wallet.getExistingWaltBalance` — баланс в старом боте Walt
  (бывший `@wallet`), с URL для перевода в Money.
- `wallet.getNfts` — коллекционные предметы (`wallet.nftItem` с
  name/description/image/image_small/content_url/lottie/attributes).
- Бэкап: `exportSecretPhrase` (→ token + список DC),
  `fetchEncryptedSecretPhrasePart` (ECDH-шифрованная часть),
  `getBackupHolderDcs`, `enableBackup` (части + новый публичный ключ +
  proof), `disableBackup`, `replaceWallet` (`inputWalletNew` /
  `inputWalletImported` с proof-подписью вызова `wallet.getProofChallenge`).
- TON Connect: `tonConnectCreateSession`, `tonConnectRegisterKey`,
  `tonConnectSubmitConnectResult`, `tonConnectGetPending`,
  `tonConnectClaimRequest`, `tonConnectSubmitResponse`,
  `tonConnectNextEventId`, `tonConnectCloseSession`,
  `tonConnectGetSessions`.

  Направление «запросы подключённого dApp» (`sendTransaction`,
  `signData`, `disconnect` — то, без чего fragment после подключения не
  может ни поставить, ни купить) — не сделано; решено, как оно будет
  устроено, когда дойдёт очередь. Запросы приходят в том же
  `tonConnectGetPending` (`Requests []TonConnectRequest`), клиент
  забирает запрос себе `tonConnectClaimRequest` (с challenge-ответом —
  доказательством ключа сессии), расшифровывает конверт ключами
  сессии и отвечает `tonConnectSubmitResponse`; движок умеет всё это
  уже (`decrypt_request`, подпись перевода, signData) — модулю не
  хватает только экспортов. Ключи сессий не хранятся по умолчанию:
  пользователь выбирает хранение чекбоксом в самом диалоге
  подключения — «хранить ключ сессии в зашифрованной базе аккаунта» —
  и выбор уходит вместе с ответом (те же `WalletConnectAnswer`).
  Хранит — запросы dApp обходятся без пароля; не хранит — каждый
  запрос спрашивает пароль, как само подключение. Если база
  расшифровывается в plain — ключ сессии из неё отбрасывается, чтобы
  он не утёк вместе с ней; пользователь после этого живёт в сценарии
  пароль-на-запрос. Отказ от чекбокса — то же самое.

**Обновления (5):** `updateWalletState`, `updateSentWalletTransaction`
(gasless?, msg_hash, transaction?), `updateWalletGaslessInfo`
(available, left, reset_at, min_amount, relayer_address),
`updateWalletTonConnectSession`, `updateWalletTonConnectPendingDisconnect`.

**Прочее:** конструкторы `onramp*` (покупка крипты), `currencyRate`,
`payments.currencyRates`.

**Гейтинг:** appconfig-флаг `wallet_available` (default true) и
`old_wallet_bot_username` (имя старого бота — ныне Walt, бывший
`@wallet`); пункт меню рисуется
только когда сервер разрешает. Это тот же механизм, что у нас уже есть
для других серверных флагов.

**Сессия и DC.** В tdesktop чтение через `wallet.getState`,
`wallet.getTransactions` и `wallet.getNfts` идёт через основную сессию
(`_stateApi` в `wallet_session.cpp`). Отдельный маршрут используется для
`toncenter.performApiRequest` и `toncenter.getStreamingUrl`:
`MTP::ShiftDcId(webFileDcId, kToncenterDcShift = 0x08)` в
`wallet_api.cpp`. В `feat/gram-wallet` запросы чтения используют
существующее соединение аккаунта, а адаптер Toncenter принимает уже
настроенный MTProto-клиент. Маршрут Toncenter для gotd требует проверки
на аккаунте с доступом к кошельку.

## 3. Веб-версии: да, и двумя разными способами

Вопрос был подсказкой — и она подтвердилась.

**WebK** ([morethanwords/tweb](https://github.com/morethanwords/tweb)):
движок таскается как готовый WASM-пакет `@ton/wallet-engine` из релиза
движка (`https://github.com/i582/wallet-engine/releases/download/v0.0.7/
ton-wallet-engine-0.0.7.tgz`), скрипт `update-wallet-engine.mjs`
следит за свежими релизами. `src/lib/wallet/engineHost.ts` — образцовый
пример хоста: движок «думает», что ходит на `https://toncenter.com`, а
хост разбирает URL (`parseToncenterUrl` режет всё вне `/api/` и пути с
`%`-эскейпами — защита от выхода за пределы провайдера) и несёт запрос
через `toncenter.performApiRequest`. Перехват `sendBoc` →
`wallet.sendTransfer` сделан там же, с той же логикой квитанции, что в
tdesktop. То есть **официальный клиент Telegram уже запускает
нативную криптографию кошелька в изолированном WASM** — ровно та
архитектура, которая обсуждалась для нас.

**WebA** ([Ajaxy/telegram-tt](https://github.com/Ajaxy/telegram-tt)):
движка нет — нужный кусок протокола переписан на чистом TypeScript:
`src/lib/ton/bip39` (мнемоника), `src/lib/ton/cell` (BOC/Cell),
`src/api/gramjs/methods/wallet.ts` (все методы `wallet.*` через GramJS),
свой Ton Connect c эмуляцией. Это доказательство второго рода: слой
протокола мал и понятен настолько, что один клиент его просто написал
заново, и он живёт.

Отсюда прямой вывод для нас: оба пути легитимны, upstream показывает
оба, и выбор — не «можно ли», а «что дешевле поддерживать».

## 4. Перенос в KomaruGram-Go

### 4.1. Что уже есть

- **MTProto и gotd.** Наш v0.162.0 — layer 229, кошелька в схеме нет.
  **gotd v0.166.1 (stable, layer 233) уже генерирует весь слой**
  `wallet.*` и `toncenter.*` — проверено по `tg/tl_registry_gen.go`
  (`const Layer = 233`, `WalletSendTransferRequestTypeID`,
  `ToncenterPerformAPIRequestRequestTypeID` и т.д.). То есть ни одной
  строчки ручного TL писать не нужно: нужен только апдейт зависимости
  (решение мейнтейнера — как и строка в `assets/dependencies.txt`).
  Есть и v0.167.0-alpha.0; для слоя 233 достаточно v0.166.1.
- **Сессии на других DC** — `pkg/dcpool` (загрузки) — уже решённая
  задача «ещё один клиент со своим ключом на выделенном DC».
- **Защищённые секреты** — `internal/messenger/security` (TPM в
  Linux, Keychain в macOS) и `securedb` (шифрованная SQLite,
  Adiantum VFS). Контракт хоста движка ложится сюда один в один;
  WindowsHello/TouchId-рода («запечатано железом») у нас нет — это
  честная дыра против tdesktop, не блокирующая остальное.
- **Журнал** — любая SQLite-таблица с CAS-обновлением.
- **WASM-окружение** — `pkg/sandbox` (wazero: память, бюджет,
  таймауты, дисковый кеш) и `wasmmodule` (пин URL + SHA-256,
  `.wasm.zst`, переменная окружения для своей сборки). Ровно тот
  конвейер, которым ходят avcdec/aacdec.
- **UI-кит** (`docs/UI_COMPONENTS.md`: `surface`, `modal`, `tabRow`…)
  и рендер-тесты; **локализация** (`docs/LOCALIZATION.md`) — все
  кошельковые строки tdesktop переносимы как ключи `lng_wallet_*`.

### 4.2. Три опции

| | A. WASM-движок | B. Порт протокола на Go | C. Только чтение |
|---|---|---|---|
| Что это | `wallet-engine` → WASM в `pkg/sandbox`, хост-импорты на Go | BOC/Ed25519/BIP39/комментарии на чистом Go (прецедент WebA) | методы MTProto без криптографии |
| Покрытие | всё, что у движка, включая TON Connect и ротацию | что напишем сами; TON Connect — большой кусок | просмотр: баланс, история, NFT, адреса |
| Новые зависимости | Rust-тулчейн для сборки (не для клиента); в клиенте — тот же `wasmmodule`-паттерн | либо `tonutils-go` (решение мейнтейнера), либо свой BOC (~сотни строк + тесты) | только апдейт gotd |
| Синхронизация с upstream | пин коммитом, как tdesktop; апдейт = перепин | вручную следить за `WalletTg`-семантикой | нечего следить |
| Сложность | средняя: шим-крейт (как Android `gram-wallet`, но wasm32-wasi) + мост async | средняя-высокая: сам TON Connect не тривиален | низкая |
| Риски | пре-1.0 движок (7 релизов за 6 недель); async-мост в однопоточном WASM (гнать executor экспортируемым poll-ом) | тонкие места: ротация (12+12), шифрованные комментарии (`0x2167da4b`, ECDH, история ключей), gasless | никаких сверх обычных |

Разворачиваю каждую.

**A. WASM-движок.** Движок уже имеет официальный wasm-таргет, но для
браузера (`wasm-bindgen`, JS-клей) — под wazero он не подходит, как не
подходит и uniffi (для wasm есть только JS). Нужен шим-крейт по образцу
Android: `gram-wallet` у них — это «тонкий JNI-крейт поверх public API
движка»; наш — такой же тонкий крейт с `extern "C"`-экспортами под
`wasm32-wasi`. Асинхронность решается так: движок внутри WASM
однопоточен, свой реактор (futures) гонится экспортируемой функцией
`poll`, которую Go вызывает из своей горутины; колбэки хоста
(секреты/журнал/HTTP) — импорты, которые Go реализует. Это самый большой
куст работы, но он конечный и изолированный. Модуль ходит через
`wasmmodule` (пин коммитом движка + SHA-256, `.wasm.zst`), исходники
сборки — в отдельном репозитории, как у libavcodec-wasm. Размер
движка мал (зависимости — криптопримитивы и BOC), для RSS это ещё один
маленький sandbox c кешем на диске.

**B. Порт на Go.** Всё, что нужно: BOC/Cell (де)сериализация, адреса
(base64 CRC32), Ed25519 (stdlib), AES-GCM (stdlib), HKDF/PBKDF2
(stdlib), BIP39 в TON-варианте (24-словная ротационная фраза), опкод
комментариев, газлесс-формат. Ссылки для тестов: фикстуры движка
(`api-dns-records-*.json`, `api-nft-*.json`, `api-jetton-*.json`…),
тесты `gram_boc` у tdesktop и страницы документации TON
([интеграция WalletTg](https://docs.ton.org/contracts/standard/wallets/telegram/integrate)
— там и вывод адреса, и ротация, и расшифровка исторических
комментариев). Для TON Connect в Go есть прецедент: тестовый сюит
движка гоняет официальный **Go-мост** TON Connect. Новая зависимость —
если не писать BOC самим, то `tonutils-go`; по правилам репозитория —
только предложение с трейдоффами, не решение.

**C. Только чтение.** Просмотр не требует ни подписи, ни фразы:
`wallet.getState` + `getTransactions` + `getNfts` + `getUserAddresses`,
прокси `toncenter.performApiRequest` для метаданных NFT/курсов,
стриминг `toncenter.getStreamingUrl`. Это идеально ложится на наш
текущий принцип «изменяемые сценарии не внедряем»: окно Money в
режиме просмотра не может ничего потерять.

### 4.3. Рекомендуемый порядок

Мой совет — не выбирать между A и B сейчас, а пройти фазами так,
чтобы выбор случился, когда есть данные:

1. **Фаза 0 — слой TL.** Апдейт gotd до ≥ v0.166.1 (решение
   мейнтейнера; правки `assets/dependencies.txt`, проверка, что слой
   233 ничего не ломает в нашем использовании). Отдельно: механизм
   сессии кошелька на shifted DC по образцу `dcpool`.
2. **Фаза 1 — окно Money, только чтение (опция C).** Пункт меню за
   appconfig-флагом `wallet_available`, панель с балансом, историей
   (`walletTransaction`), коллекционными, курсами; переводы из чатов
   отображаются (пузырь перевода, как `history_view_gram_transfer`),
   но без отправки. Рендер-тесты (`WALLET_PNG`-переменные по образцу
   существующих), `-demo`-магазин с выдуманным кошельком. Это уже
   честная фича, видимая пользователю.
3. **Фаза 2 — выбор движка для подписи.** Прототип A (шим-крейт в
   WASM, `pkg/sandbox`-хост) против прикидки B (BOC + перевод), на
   testnet-кошельке ([wallet.ton.org](https://wallet.ton.org) —
   движковый веб-пример, тестнет). Отправка `wallet.sendTransfer` —
   первое изменение состояния в клиенте; сюда же газлесс.
4. **Фаза 3 — хвосты.** TON Connect, облачный бэкап (ECDH с
   holder-DC), ротация, onramp, перенос подарков. Каждый — отдельный
   спор о изменяемых сценариях.

Что фаза 1 даёт сразу: сравнение с tdesktop в
`ARE_WE_TDESKTOP_YET.md` получит раздел кошелька с честным 🟡/❌, а не
молчанием.

### 4.4. Чего мы не сможем проверить без мейнтейнера

- Поведение выделенного DC кошелька и сам флаг `wallet_available` на
  живом аккаунте (у всех ли он включён, что возвращает до первого
  открытия кошелька).
- Gasless-квота и релеер вживую (`updateWalletGaslessInfo`).
- Стриминг `toncenter.getStreamingUrl` на практике (протокол
  WebSocket-а в схеме не описан; в tdesktop он реализован, но
  документировать его надо по коду `wallet_stream.cpp`).
- Перенос уникальных подарков «на карту» — требует аккаунта с
  подарками.

### 4.5 WASM-модуль: репозиторий, версии, артефакт

Исходники модуля живут в отдельном репозитории
[komarugif/gram-wallet-wasm](https://github.com/komarugif/gram-wallet-wasm)
и собираются в `.wasm.zst`. При первом обращении клиент загружает модуль
с закреплённого коммита, сверяет SHA-256 и сохраняет файл в кэш.
Для разработки можно подставить свою сборку через `KOMARUGRAM_WALLET_WASM`.
Текущий исходный коммит и инструкции сборки указаны в
[GRAM_WALLET_TESTNET.md](GRAM_WALLET_TESTNET.md#rebuild-and-verify-the-wallet-module).

**Первый артефакт с колбэками, v0.0.2** (проверен 30.11.2026):
полный контракт хоста движка. Колбэки хоста (statusless HTTP, защищённые
секреты, журнал) — синхронные импорты модуля `host`, которые реализует
Go; операции движка — блокирующие экспорты: раз импорт отвечает внутри
самого вызова, футуры движка ни на что не «спят», и `block_on` доводит
операцию до конца внутри одного вызова — реактор и poll-мост не нужны.
Данные — JSON (все типы движка — serde camelCase) через один scratch-буфер
`[u32 длина][байты]`. Таблицы ABI — в README модуля. Проверено вживую под
wazero: создание (мнемоника легла в хранилище через импорт секретов),
показ фразы (через импорт авторизации), refresh (два запроса к Toncenter
через HTTP-импорт, ответы из фикстур) и снапшот с аккаунтом.

| Что | Версия |
|---|---|
| `wallet-engine` | коммит `e59e0d8` (≈v0.0.7, пин tdesktop 7.3.1), git-зависимостью Cargo |
| rustc | 1.100.1 (2026-11-25), запинен в `rust-toolchain.toml` (движок просит ≥1.96.1) |
| цель | `wasm32-wasip1` |
| профиль | release, `opt-level = "s"`, `panic = "abort"` |
| размер | 3.92 МБ (упакован в `.wasm.zst` — 850 КБ) |
| SHA-256 (wasm) | `4dd326e482880449f65f566216530b8484e7c57f0ba591bdc51c34619e541a72` |
| SHA-256 (`.wasm.zst`, то, что пинит клиент) | `f3ddab4722ff56da6b35f8ab41f862da7d7838a700af5bf58f40737659d4a386` |
| Коммит артефакта | `91ff92c` в репозитории модуля |

**Ловушка Windows при сборке** (задокументирована и в README модуля): у
Rust нет хостового линкера — build-скрипты и proc-макросы линкуются как
обычные программы. В Git Bash cargo хватает coreutils-`link` из
`/usr/bin` вместо MSVC `link.exe` (ошибка выглядит как `link: extra
operand`). Решение — либо Visual Studio Build Tools, либо портативный
winlibs MinGW первым в `PATH` + хост-тулчейн
`stable-x86_64-pc-windows-gnu` (так собраны релизы). Ещё одна тонкость:
`rust-toolchain.toml` с `channel = "1.100.1"` резолвится в тулчейн
дефолтного хоста (MSVC-флейвор); на машине без MSVC нужен
`RUSTUP_TOOLCHAIN=stable-x86_64-pc-windows-gnu`.

Что дальше в модуле: сеть как параметр `shim_create_wallet` (сейчас
запинен testnet), отправка перевода (подпись через импорт секретов,
посылка через особый путь `wallet.sendTransfer`) и ротация. TON Connect
уже в модуле (04.12.2026, коммит `0889703`): аккаунт, подпись proof,
вывод ключа сессии (хранится в состоянии модуля до drop), челлендж и
запечатывание события connect/отказа — проверено полным кругом под
wazero Go-тестом (challenge собран Go NaCl box и открыт движком).
Просмотр в Money уже получает данные через `wallet.*` без запуска WASM.
Для HTTP-импорта движка подготовлен адаптер `toncenter.performApiRequest`.
Остаётся подключить его к выделенной сессии Toncenter, секреты к
`security`/`securedb`, журнал к SQLite.

## 5. Открытые вопросы

1. **Нужен ли кошелёк нам вообще сейчас.** Это самый большой
   изменяемый сценарий из всех, что у нас могли бы быть (деньги,
   подпись транзакций, фразы). Ответ не технический.
2. **Слой 233 у gotd** — проверить дифом схем, не потерялся ли
   что-то из наших 144 методов при апдейте (миграция v0.162 → v0.166 перепрыгивает пять минорных релизов).
3. **Windows Hello / TouchId-рода защиты** — у нас TPM/Keychain есть,
   а «запечатывания под биометрию» нет; если делать фазу 2, решать,
   чем заменять на каждой платформе (Haiku — отдельная песня).
4. **`wallet.getExistingWaltBalance`** и миграция из Walt (бывший
   `@wallet`) — стоит ли поддерживать показ «старого» баланса.

## Ссылки

- Движок: https://github.com/i582/wallet-engine (README, WASM.md,
  TON_CONNECT.md; фикстуры тестов).
- Дока TON про Money: https://docs.ton.org/onboarding/wallet-apps/telegram;
  интеграция WalletTg: https://docs.ton.org/contracts/standard/wallets/telegram/integrate.
- WebK: https://github.com/morethanwords/tweb (`src/lib/wallet/`,
  `scripts/update-wallet-engine.mjs`).
- WebA: https://github.com/Ajaxy/telegram-tt (`src/lib/ton/`,
  `src/api/gramjs/methods/wallet.ts`).
- tdesktop: `Telegram/SourceFiles/wallet/`, `gram/`,
  `mtproto/scheme/api.tl` (layer 230),
  `build/prepare/prepare.py` (stage `wallet-engine`, пин `e59e0d8`).
- Android: `TMessagesProj/jni/gram-wallet`, `jni/wallet-engine`
  (сабмодуль), `prebuild/build_wallet_engine.sh`.
- gotd: v0.166.1 `tg/tl_registry_gen.go` — `const Layer = 233`, полный
  `wallet.*`/`toncenter.*`.
- Клоны-помощники: `gettele/money` (следит за пинами движка у tdesktop
  и iOS и держит патчи), `TONresistor/wallet-engine` (зеркало/форк).
