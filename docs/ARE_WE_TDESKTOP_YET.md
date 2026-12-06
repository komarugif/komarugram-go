# Are we tdesktop yet?

Честный ответ на вопрос, сколько KomaruGram-Go уже покрывает из Telegram
Desktop. Исходный обзор по ветке `docs-research` дополнен изменениями
`feat/gram-wallet` по коммит `4b6c97a`. Базовый эталон — [Telegram Desktop
7.3.1](https://github.com/telegramdesktop/tdesktop/releases/tag/v7.3.1). Для
карточки кошелька в профиле использован исходник 7.5.0. Второй ориентир —
Telegram для Android, для происхождения фич — форки
AyuGram, materialgram и KomaruGram (`ayugram/`, `materialgram/`, `komarugram/`).
Устаревший `PLAN.md` заменён этим документом и `TECH_DEBT.md` (техдолги).

Это не план и не реклама: каждый раздел называет и то, что покрыто, и то,
чего нет. Все тезисы проверены по коду с обеих сторон; утверждения,
которые не проверялись вживую (на настоящем аккаунте или на настоящем
железе), помечены как непроверенные — так же честно, как сами фичи.

## Как читать статусы

Статус — покрытие относительно tdesktop 7.3.1:

- ✅ есть — поведение эквивалентно;
- 🟡 частично — перечислено, чего именно не хватает;
- ❌ нет — у tdesktop есть, у нас нет;
- ➖ отличие — у tdesktop такого нет: наш собственный путь.

Происхождение фичи:

- **[td]** — порт из Telegram Desktop;
- **[fork]** — из AyuGram / materialgram / KomaruGram (переносим поведение, не код);
- **[android]** — из Telegram для Android;
- **[own]** — придумано в KomaruGram-Go, у tdesktop такого нет;
- **[branch]** — пока есть только в несмерженной ветке (см. раздел 13).

## Ответ вкратце

**Повседневное ядро — да, tdesktop-уровня: чтение, переписка, медиа, поиск,
папки, боты, локальный офлайн.** Глубина — нет: администрирование групп и
каналов почти целиком отсутствует. Поддержаны переводы GRAM и TON Connect
(раздел 14); оплаты по инвойсам, отправки подарков, бустов, игр,
публикации историй и облачных правил приватности нет; из системного —
автозапуск, регистрация обработчиком `tg://` и автообновление. Многое из
этого — не упущение, а осознанная осторожность: изменяющие сценарии (регистрация,
администрирование, оплаты, управление сеансами и облачным паролем) клиент держит
в readonly, пока к реализациям не накоплено доверие.

По подсчёту раздела 12 в ветке **172 явных MTProto-метода**, на 24 больше,
чем в `main` при той же методике. У tdesktop 7.3.1 найдено **560** методов
по строгому шаблону вызова, из них **151** есть и у нас (≈27% выборки).
Полная схема этого релиза содержит 850 функций (layer 230).

Чем мы отличаемся в плюс: офлайновый поиск по всей истории (FTS5), шифрование
локальных данных всерьёз (TPM 2.0 + мастер-пароль + Adiantum SQLite), свои
шрифты и наборы эмодзи, rich text со своим instant view, устойчивая очередь
отправки, wasm-песочница для чужих декодеров, прокси трёх видов.

## Разделы

| № | Раздел | Вердикт |
|---|--------|---------|
| 1 | Аккаунты, вход и защита данных | Вход (телефон, QR, 2FA), tdata-импорт, TPM-шифрование — есть; нет регистрации, восстановления 2FA, завершения сеансов, экспорта |
| 2 | Список чатов | Папки, архив, закрепы, ссылки папок — полный цикл; нет полного меню строки, значков упоминаний и реакций, настроек архива |
| 3 | История и отображение | Пузыри, реакции, треды, форумы, спойлеры, IV — да; нет unread bar, подарков карточками, платежей |
| 4 | Композер и отправка | Самый плотный слой: файлы, альбомы, правки, черновики, outbox; нет расписания, «без звука», inline-ботов, записи кружков |
| 5 | Медиа и звук | Свой плеер (голосовые, кружки, музыка), просмотрщик, аватарки, wasm-декодеры; видео — внешний ffmpeg; нет плавающего кружка |
| 6 | Поиск | Серверный и офлайновый (FTS5 — шире tdesktop); нет фильтров поиска, календаря, списка контактов |
| 7 | Профили, контакты, истории | Карточка профиля и saved music — да; истории — только просмотр чужих; контакты и блокировки — без управления |
| 8 | Группы и каналы | Клиент — «участник, не управляющий»: админирование почти целиком нет; monoforum поддержан |
| 9 | Боты и Mini Apps | Кнопки, клавиатуры, команды и вход через Telegram — да. Mini Apps запускаются во внешнем браузере или в WebView2 на Windows. Inline-режима, оплаты по инвойсам и игр нет |
| 10 | Настройки, приватность, данные, прокси | Свои настройки; privacy rules нет; данные и память — фаза 0; прокси — шире tdesktop |
| 11 | Платформы | Окна (блюр, рамка), трей, один экземпляр — да; нет автозапуска, tg://-обработчика, автообновления |
| 12 | API-слой | 172 явных метода, из них 151 из выборки tdesktop из 560 методов. Прирост к `main` — 24 метода |
| 13 | Ветки, не слитые в main | gio-faster (GPU-декодирование), html-widgets (HTML-виджеты), neon/vibecode (Windows-обвязка) — добавляют к покрытию |
| 14 | Money / Gram Wallet | 🟡 Просмотр, фраза восстановления, переводы GRAM, карточка в профиле, TON Connect и управление подключёнными приложениями. Подключение на fragment.com проверено вживую. Запросы подключённого dApp ждут живой проверки |

Техдолг (открытые хвосты закрытых пунктов и «не проверено вживую») вынесен
в отдельный документ: `TECH_DEBT.md`.

---

## 1. Аккаунты, вход и защита данных

Слой аккаунтов закрыт плотнее, чем можно ожидать от клиента на Gio: вход по
телефону и QR, 2FA, несколько аккаунтов в отдельных окнах, импорт `tdata`,
диалоги мёртвой сессии, заморозки и ошибки подключения, выход с завершением
сеанса, а защита локальных данных (TPM 2.0 + мастер-пароль + Adiantum SQLite)
сделана строже, чем в Telegram Desktop. Главные дыры против tdesktop 7.3.1 —
нет регистрации нового аккаунта, нет восстановления облачного пароля по e-mail,
список сеансов просматривается без завершения и нет экспорта данных.

### Покрытие

- ✅ **Вход по телефону, коду и 2FA** [td]. `internal/messenger/account/signin.go`
  поверх gotd (`auth.sendCode` → `auth.signIn` → `auth.checkPassword`);
  экраны — `internal/messenger/ui/login.go`. Код спрашивается, пока соединение
  ещё устанавливается; назад («Назад») возвращает к номеру; неверный код и
  пароль спрашиваются снова; флудвейт показывается. У tdesktop это
  `tdesktop/Telegram/SourceFiles/intro/` (`intro_phone.cpp`, `intro_code.cpp`,
  Проверен вживую мейнтейнером на настоящем аккаунте, как и все остальные типы входа (телефон, QR, 2FA, tdata); PLAN и README этих проверок не зафиксировали, поэтому черновик исследования ошибочно считал вход непроверенным. Синтетический путь тоже есть (`-demo-signin`, `cmd/messenger/demo_signin.go`).
- ✅ **QR-вход** [td]. `account.signin.signInWithQR`: `auth.exportLoginToken`
  до токена (`AuthLoginTokenMigrateTo` — импорт на домашний DC), код рисует
  `internal/messenger/ui/login_qr.go`; ссылка `tg://login?token=…`, токен живёт
  ~30 с и меняется. У tdesktop — `intro/intro_qr.cpp`. (В задании значилось
  «у нас вроде нет» — код говорит обратное.)
- ✅ **Несколько аккаунтов, окно на каждый** [td]. `cmd/messenger/account_host.go`,
  реестр — `internal/messenger/account/registry.go` (SQLite: пользователь id,
  домашний DC, отпечаток ключа, имя, телефон, аватар). Один локальный аккаунт
  владеет одной авторизацией и одним соединением на ключ
  (`account/lock_*.go`). У tdesktop — `main/main_domain.cpp`, до трёх
  аккаунтов и переключение в меню; у нас переключение — окнами из настроек.
- ✅ **Выход с завершением сеанса** [td]. `cmd/messenger/account_host.go`
  `LogOut`: окно закрывается, `auth.logOut` ждёт не дольше 30 с, локальные
  данные и строка реестра удаляются. У tdesktop — `settings/sections/settings_main.cpp`.
- ➖ **Удаление локальных данных без завершения сеанса** [own].
  `account.Manager.Remove` (`account/account.go:640`): реестр, сессия и кеш
  истории стираются, сеанс на сервере живёт. У tdesktop «Выйти» всегда
  завершает сеанс.
- 🟡 **Список сеансов и устройств** [td]. Просмотр —
  `internal/messenger/tgstore/sessions.go` (`account.getAuthorizations`) и
  `internal/messenger/ui/sessions.go`: своё устройство первым, остальные по
  свежей активности, прерванные паролем отдельно, иконки по платформе,
  обновление раз в минуту, IP скрыт в приватном режиме (PLAN.md:224).
  Чего не хватает: **завершение одного сеанса** (`account.resetAuthorization`,
  у tdesktop — `main/main_account.cpp:615`, кнопка в
  `settings/sections/settings_active_sessions.cpp:481`) и «**Завершить все
  другие сеансы**» (`lng_sessions_terminate_all`,
  `settings_active_sessions.cpp:959`).
- ✅ **Мёртвая сессия** [own]. `internal/messenger/tgstore/session.go:29`:
  `AUTH_KEY_DUPLICATED`, `SESSION_REVOKED`, `SESSION_EXPIRED`,
  `AUTH_KEY_UNREGISTERED`/`AUTH_KEY_INVALID`, `USER_DEACTIVATED`,
  `USER_DEACTIVATED_BAN` → `model.SessionEnd` → диалог
  `internal/messenger/ui/session_ended.go` с причиной и «Выйти»; аккаунт не
  удаляется сам, кеш остаётся для офлайн-чтения. У tdesktop при
  `AUTH_KEY_DUPLICATED` ключи просто перегенерируются
  (`main/main_account.cpp:631`, `resetAuthorizationKeys`) — без диалога.
- ✅ **Заморозка аккаунта** [own]. `model.Freeze` (`model/session.go:51`) из
  `help.getConfig`; плашка и диалог — `internal/messenger/ui/frozen.go`.
  Аналога в tdesktop 7.3.1 в коде не нашёл.
- ✅ **Ошибка подключения** [own]. `internal/messenger/ui/connection_failed.go`:
  диалог «Аккаунт не подключён» с причиной и «Повторить», кеш читается;
  ошибки до первого окна — системное окно сообщения (`internal/alert`).
  У tdesktop — просто окно с кнопкой «Повторить» (`mtproto/connection_*.cpp`).
- ✅ **Импорт tdata** [own]. `pkg/tdata` (`ReadZip`, `ReadDir`,
  `ReadDatabase`): zip-архив, каталог и расшифрованная база Telegram Desktop;
  флаг `-tdata` (`cmd/messenger/main.go:72`), повторный импорт той же
  авторизации — no-op, второй ключ того же пользователя отказывается вместо
  перезаписи (`account/account.go:583`). Читаются и сессии Telethon/Pyrogram
  (`pkg/tdata/database.go:79,209`). У tdesktop импорта нет: он и есть источник.
- ✅ **Защита локальных данных: TPM 2.0 + мастер-пароль** [own].
  `internal/messenger/security/security.go`: случайный корневой ключ, запечатан
  TPM-объектом (авторизация ключа выведена из пароля Argon2id, 3 прохода,
  64 МиБ), защита от перебора и привязка к корню хранения TPM; на macOS —
  keychain (`security/keychain_darwin.go`), без TPM — пароль один
  (4 прохода, 128 МиБ, `security/password.go`). Корневой ключ вне памяти
  процесса не существует. У tdesktop защита `tdata` — это локальный passcode:
  PBKDF2-HMAC-SHA512, 100 000 итераций, а без него один проход по пустому
  пасскоду (`storage/details/storage_file_utilities.cpp:31,365`) — файлы
  `tdata` не шифруются.
- ✅ **Шифрованные SQLite и сессии (Adiantum)** [own]. `internal/messenger/securedb/securedb.go`
  (`go-sqlite3` VFS Adiantum, свой ключ на базу); реестр аккаунтов, кеш
  истории и состояния обновлений — шифрованные; сессия gotd — конверт
  XChaCha20-Poly1305 (`account/signin.go:558`, `fileStorage`). Отключение
  защиты для бэкапа — из настроек, с повторной проверкой пароля у исходного
  TPM (`security.Manager`, `securedb.CopyPlain`).
- 🟡 **Визуальный лок окна и автоблокировка** — сравнимо с passcode tdesktop,
  с отличием. `internal/messenger/ui/window_lock.go`, `app.go:2158`
  (`checkWindowLock`), триггеры независимы: простой (`AutoLockMinutes`:
  0, 1, 5, 15, 30, 60, 120 минут), сворачивание, закрытие в трей; снятие лока
  снова спрашивает мастер-пароль; соединение и ключ не трогаются. Отличия от
  tdesktop: (1) лок работает **только при включённой защите данных**
  (`app.go:2163`), у tdesktop passcode — `boxes/passcode_box.cpp` +
  `core/application.cpp:1433` (`checkAutoLock`) — независим и всегда; (2) лок
  визуальный: окно не рисует содержимое, у tdesktop блокируется всё приложение
  целиком. У tdesktop есть `boxes/auto_lock_box.cpp` — выбор таймаута; у нас —
  слайдер в «Безопасности».
- ➖ **Демо-вход** [own]. `-demo-signin` (`cmd/messenger/demo_signin.go`):
  весь путь до аккаунта — офферы установки и защиты, номер, код `12345`,
  облачный пароль `demo` с подсказкой — на данных в памяти.

Прокси — не этот раздел: см. раздел «Прокси».

### Чего нет по сравнению с tdesktop 7.3.1

1. **Регистрация нового аккаунта** — ❌. `account.ErrNoAccount`
   (`signin.go:44`) честно говорит «номер не зарегистрирован» и прекращает;
   `auth.signUp` не вызывается. У tdesktop — `intro/intro_signup.cpp`.
2. **Восстановление облачного пароля по e-mail** — ❌. Код через
   `auth.requestPasswordRecovery`/`auth.recoverPassword` не отправляется; в
   `codeInfo` (`signin.go:518`) код, требующий e-mail
   (`AuthSentCodeTypeSetUpEmailRequired`), сразу `ErrCodeUnsupported`. У
   tdesktop — `intro/intro_email.cpp` и восстановление в `intro_password_check.cpp:237`.
3. **Управление облачным паролем из клиента** — ❌. `account.getPassword`
   используется только при входе (`signin.go:235`); смены пароля, подсказки,
   e-mail восстановления и passkeys нет. У tdesktop —
   `settings/sections/settings_cloud_password/` и `boxes/passcode_box.cpp`
   (`ConfirmRecoveryEmail`), у нас же это делает «входом заново» на другом устройстве.
4. **Завершение сеансов из списка устройств** — ❌ (см. 🟡 выше): список есть,
   кнопок завершения нет. Второй ориентир — telegram-android
   (`TwoStepVerificationActivity` + завершение сеансов), тоже не перенесён.
5. **Экспорт данных** — ❌. У tdesktop полный экспорт истории, фото, файлов и
   настроек в HTML/JSON с выбором диапазона (`export/export_manager.cpp`,
   `export/export_controller.cpp`, вызов из
   `settings/sections/settings_information.cpp`); у нас — только «Сохранить
   как HTML» отдельного сообщения (`internal/messenger/richhtml/`, порт
   `iv/iv_rich_message_html_export.cpp`). Экспорт аккаунта в tdata-архив
   написан (`pkg/tdata/zip.go:106,133`, `tdata_create.go`), но в UI и флагах
   не предложен — внешних вызовов `WriteZip`/`WriteDir` вне тестов нет.
6. **Отклонение неподтверждённого входа** — ❌. У tdesktop запрос из кода
   подтверждения на другом устройстве показывает `boxes/unconfirmed_auth_denied_box.cpp`;
   у нас `updateLoginToken` обрабатывается только как успех входа.
7. **Лок, работающий без защиты данных, и пасскод-экран при запуске** — 🟡.
   У tdesktop passcode ставится независимо и закрывает весь процесс, включая
   список аккаунтов до их чтения (`core/application.cpp:547`); у нас до
   мастер-пароля ничего не читается только потому, что реестр зашифрован, —
   но без включённой защиты лока нет вовсе.

### Наши отличия от tdesktop

- **Шифрование локальных данных всерьёз** [own]: всё сохранённое — реестр
  аккаунтов, сессии, кеш истории — шифруется (Adiantum SQLite, конверты
  XChaCha20-Poly1305) и привязано к TPM 2.0 (keychain на macOS). У tdesktop
  `tdata` защищён лишь PBKDF2-паролем, а без пасскода лежит открытым. Плата —
  честно написана в «Безопасности»: забытый мастер-пароль или затёртый TPM
  делают данные невозвратными, у tdesktop passcode просто убирается входом заново.
- **Привязка к машине** [own]: запечатанный TPM-объект не открывается под
  другим корнем хранения, так что скопированный каталог конфигурации не
  открывается на другой машине даже при слабом пароле; у tdata «замок» —
  только сам пароль.
- **Импорт tdata и чужих сессий** [own]: аккаунт приезжает из zip-архива или
  каталога Telegram Desktop, из расшифрованной базы и из сессий
  Telethon/Pyrogram (`pkg/tdata/database.go`), по `-tdata`, без выхода из
  самого tdesktop.
- **Удаление аккаунта с сохранением сеанса** [own] и **диалоги мёртвой
  сессии, заморозки и ошибки подключения с сохранением кеша** [own] — у
  tdesktop выход всегда завершает сеанс, а мёртвый ключ перегенерируется тихо.
- **Демо-вход** [own]: путь входа проходится на данных в памяти, без сети и
  установки — для проверки UI входа (`-demo-signin`).

Честности ради: в PLAN.md и README_FULL.md ни один из входов не был отмечен как проверенный вживую — поэтому черновик исследования считал их непроверенными. Мейнтейнером все четыре типа входа (телефон, QR, 2FA, tdata) проверены вживую на настоящих аккаунтах. Диалоги мёртвой сессии и «не подключён» проверены рендером (`SESSION_PNG_DIR`); техдолг закрытых пунктов этого раздела (проверка целостности баз Adiantum, политика хранения) — в отдельном документе.

---

## 2. Список чатов: папки, архив, закрепы, счётчики

Слой списка диалогов у KomaruGram-Go самый проработанный после истории: папки
вошли в main вместе со смерженной веткой feat/folders (PR #50, HEAD f439046)
и закрывают ядро поведения tdesktop 7.3.1 — создание/правка/удаление/сортировку
папок, include/exclude с флагами, раздельные закрепы главного списка и папок,
архив с `folders.editPeerFolders`, импорт и шаринг `t.me/addlist`. Чего
главного не хватает: полноценного контекстного меню строки чата (mute, delete,
clear history, «новое окно», непрочитан-маркер), значков упоминаний и
непрочитанных реакций в строке, настройки архива (`keep_archived_*`) и QR-кода
для ссылок папок. Вывод: повседневный сценарий «открыть нужный чат из списка»
покрыт эквивалентно tdesktop; меню строки и счётчики — самый заметный отрыв.

### Покрытие

- ✅ **Папки: создание, правка, удаление** — [td]. Settings → Chat Folders
  под Chat Settings, редактор с черновиком и подтверждением выхода
  (`internal/messenger/ui/folder_editor.go`, `settings_folders.go`; tdesktop:
  `settings/sections/settings_folders.cpp`, `boxes/filters/edit_filter_box.cpp`).
  Сохранение `messages.updateDialogFilter`, удаление с пустым leave-набором,
  лимиты `dialog_filters_limit`/`dialog_filters_chats_limit` из конфига
  (`internal/messenger/model/premium.go`).
- ✅ **include/exclude и флаги (contacts, non-contacts, groups, channels,
  bots; exclude muted/read/archived)** — [td]. `model/folders.go`
  (`FolderTypes`, `Contains`, `Chats`), сопоставление с кешем обоих списков.
  Селекторы пиров — переиспользованный список пересылки с мультивыбором и
  локальным поиском по username (`ui/folder_peer_picker.go`).
- ✅ **Порядок папок** — [td]. `messages.updateDialogFiltersOrder`
  (`tgstore/dialog_filters.go:ReorderFolders`), «Все чаты» (ID 0) фиксирован
  первым, с Premium переставляем (`model.ReorderedFolders`, premium-флаг);
  drag за рукоятку в настройках. У tdesktop дополнительно перетаскивание прямо
  в строке вкладок (`window/window_filters_menu.cpp`) — у нас только в
  настройках.
- ✅ **Рекомендованные папки** — `messages.getSuggestedDialogFilters` как
  шаблоны создания (`tgstore/dialog_filters.go:SuggestedFolders`).
- ✅ **Значки папок и теги** — [td] серверные теги
  (`messages.toggleDialogFilterTags`, цвет папки, `model/folder_tags.go`,
  `ui/folder_tags.go`: теги рисуются в строке чата, тег открытой папки
  скрывается, как в tdesktop) плюс **локальные теги** для аккаунтов без
  Premium — [own], предложение из `docs/CHAT_FOLDERS.md` (цвета по folder ID
  в локальной коллекции, вне правок фильтра).
- ✅ **Emoticon папки** — [td]. Редактор выбирает эмодзи-иконку
  (`ui/folder_editor.go`), в навигации рисуется текстом эмодзи или значком по
  типам (`ui/icons.go:folderIcon`). 🟡 custom-emoji emoticon рисуется как
  текст, без векторного рендера.
- ✅ **Приглашения в папку (shared folder links)** — [td]. Полный цикл:
  `chatlists.checkChatlistInvite` → preview с already/missing пирами →
  `joinChatlistInvite`; создание/переименование/отзыв ссылок
  (`chatlists.exportChatlistInvite`, `getExportedInvites`,
  `editExportedInvite`, `deleteExportedInvite`; `tgstore/folder_links.go`,
  `ui/folder_links.go`, `folder_invite.go`, `folder_share_card.go`); баннер
  обновлений с `chatlists.getChatlistUpdates`/`joinChatlistUpdates`/
  `hideChatlistUpdates` и удаление импортированной папки с выбором чатов
  (`chatlists.leaveChatlist`, `getLeaveChatlistSuggestions`;
  `tgstore/shared_folders.go`, `ui/shared_folders.go`). Коммиты 5f0a9fb,
  ba0e5f5, 738663b. 🟡 нет QR-кода ссылки (tdesktop: `InviteLinkQrBox`).
- ✅ **Архив** — [td]. Карточка архива в «Все чатах» с превью последних
  чатов и ответная карточка «Все чаты» в архиве (`ui/chat_archive.go`);
  перенос чатов `folders.editPeerFolders` (ID 1/0), `updateFolderPeers` из
  ответов и других сессий (`tgstore/archive.go`, `dialogs_kept.go`);
  «Archive and Mute» для новых нон-контактов (`tgstore/archive_mute.go`,
  Premium; локальная версия — [fork], AyuGram-Local-Premium:
  `tgstore/local_archive_mute.go`). Внутри архива папка матчится без правила
  ExcludeArchived (`model.ContainsArchived`) — как в tdesktop.
  🟡 нет: сворачивания/переноса архива в главное меню, mute самой строки
  архива, окна настроек `keep_archived_unmuted`/`keep_archived_folders`.
- ✅ **Закрепы чатов** — [td]. `messages.toggleDialogPin`, порядок
  `PinRank`, лимит `dialogs_pinned_limit` из конфига с тостом про Premium и
  обработкой `PINNED_DIALOGS_TOO_MUCH` (`tgstore/pin.go`); обновления из
  других клиентов (`updateDialogPinned`, `updatePinnedDialogs`). Сверено с
  кодом: реализация шире, чем в `docs/PLAN.md` (см. ниже).
- ✅ **Перестановка закрепов перетаскиванием** — [td]. В PLAN заявлена
  «не сделанной», в main уже есть: drag закреплённой строки в «Все чатах» с
  `messages.reorderPinnedDialogs` (force) — `ui/chatlist_reorder.go`,
  `tgstore/pin.go:ReorderPinned`. Только в главном списке; в папках и архиве
  порядок закрепов меняется только через меню закрепа/открепа.
- ✅ **Закрепы внутри папок** — [td]. `Folder.Pinned` отдельный от
  главного списка, «Закрепить в папке» из меню строки
  (`ui/chatlist_menu.go`, `model/folders.go:FolderPinChat`,
  `Folder.Chats` → `setPinOrder`). Перетаскивания внутри папки нет.
- ✅ **«Прочитано» для папки** — [td]. Массовое чтение по снимку папки
  (форумы, ручные метки, подтверждение >1000, `menu_mark_as_read.cpp`) —
  `tgstore/folder_read.go`, `ui/folder_context_menu.go`.
- ✅ **Счётчики и значки строки** — 🟡. Непрочитанный счётчик (серый у
  заглушённой), булавка у закрепа без непрочитанного, черновик в превью с
  учётом его даты в сортировке (`model.Chat.SortTime`), индикатор набора
  (`layoutLine` → `activity`), точка онлайна (`chatOnline`) — всё есть
  (`ui/chatlist.go`, `ui/chatlist_preview.go`). ❌ значок упоминаний
  (`@`): `model.Chat.UnreadMentions` хранится и используется массовым
  чтением, но в строке не рисуется (рисуется только в списке тем форума).
  ❌ счётчик непрочитанных реакций — в модели его нет вовсе (tdesktop:
  `dialogs/dialogs_entry.cpp`, `state.reactions`). Счётчик папок в
  навигации считает чаты, а не сообщения (`folderbar.go:unreadChats`).
- 🟡 **Контекстное меню строки чата** — [td]. Наше меню
  (`ui/chatlist_menu.go`): закрепить/открепить (общий список и папка),
  «Прочитано», «Разгруппировать»/сообщество [own], добавить/убрать из папки,
  архивировать/вернуть. Меню tdesktop (`window/window_peer_menu.cpp`,
  `fillContextMenuActions`) шире: «новое окно», скрытие промо, подменю mute,
  переключатель «непрочитано» (у нас только «прочитано»), просмотр профиля,
  блокировка пользователя, бан в канале, «очистить историю», удаление/покидание
  чата. Mute как действие доступно только из шапки открытого чата
  (`ui/composer_permissions.go`), из списка — нет.
- ✅ **Поиск и недавние** — ➖ сделано иначе. Отдельный раздел навигации
  (`ui/search.go`, `ui/search_recent.go`, недавние в зашифрованном кеше —
  `tgstore/recent.go`) вместо строки поиска над списком у tdesktop
  (`dialogs/dialogs_search_from_controllers.cpp`); фильтра «от участника»
  (`SearchQuery` без from-пира) и локального фильтра списка при наборе нет.
- ➖ **Раскладка навигации** — [own]: сайдбар/шторка с блоком папок и
  горизонтальная полоса папок над списком при скрытом сайдбаре
  (`ui/folderbar.go`, `sidebar.go`, `drawer.go`; коммит 22f006d) вместо
  вкладок-фильтров tdesktop (`window/window_filters_menu.cpp`).
  После первых трёх разделов остальные разделы сайдбара уходят в меню
  «Ещё»; группа папок остаётся развёрнутой (`sidebar.go`).
- ➖ **Сообщества одним чатом** — [own]: схлопывание чатов сообщества в одну
  строку с бейджем и «Разгруппировать» (`model.Chat.Collapsed`,
  `communityRows`); у tdesktop сообщества-«папки» внутри списка выглядят
  иначе. Подробно — в разделе про группы.
- ➖ **Local Premium закрепы** — [fork] (AyuGram): локальные закрепы сверх
  серверного лимита с синхронизацией реальных
  (`tgstore/local_pins.go`).

### Чего нет по сравнению с tdesktop 7.3.1

1. **Полное контекстное меню строки чата**: нет mute/unmute из списка,
   «непрочитано» (обратный маркер), «новое окно», скрытия промо-чата,
   блокировки, «очистить историю», удаления/покидания чата, перехода в
   профиль. Это главное каждодневное отставание
   (`window_peer_menu.cpp:fillContextMenuActions`).
2. **Значок упоминаний `@` в строке** — данные есть (`model.Chat.UnreadMentions`,
   `tgstore/folder_read.go`), в списке не рисуются; упоминания видно только
   в списке тем форума (`ui/forum.go`).
3. **Счётчик непрочитанных реакций** в строке — нет ни в модели, ни в UI.
4. **Настройки архива** `keep_archived_unmuted`/`keep_archived_folders` и
   mute самой строки архива, сворачивание/перенос архива в главное меню,
   «как это работает» (`window_peer_menu.cpp:2046–2100`,
   `settings/sections/settings_advanced.cpp`) — нет; есть только
   «Archive and Mute» для новых нон-контактов.
5. **QR-код ссылки папки** (`boxes/filters/edit_filter_links.cpp`) — есть
   копирование и шаринг карточкой, QR нет.
6. **Перетаскивание закрепов внутри папок и архива** — drag-реордер только
   главного списка; закрепы архива не читаются вовсе (`tgstore/pin.go`:
   «only the main list is read»).
7. **Фильтр «от участника» и локальная фильтрация списка при наборе** —
   поиск у нас отдельным разделом, без from-фильтра
   (`dialogs_search_from_controllers.cpp`).
8. Мелочи: счётчик папки в навигации — число чатов, а не сообщений;
   emoticon папки без рендера custom emoji.

### Наши отличия от tdesktop

- **Навигация папок** [own]: сайдбар/шторка с группой «Chat Folders» и полоса
  чипов над списком при скрытом сайдбаре вместо вкладок-фильтров над списком;
  карта архива — карточка с превью последних чатов, а не строка архива
  (`ui/folder_archive.go` → `ui/chat_archive.go`).
- **Локальные теги папок** [own]: для аккаунтов без Premium теги имени и цвета
  считаются локально из membership и хранятся вне фильтров
  (`ui/folder_tags.go`, предложение в `docs/CHAT_FOLDERS.md`).
- **Сообщества одним чатом** [own]: чаты сообщества схлопываются в одну
  строку с бейджем, «Разгруппировать» из меню списка возвращает их по
  отдельности (`model.Chat.Collapsed`, `ui/chatlist.go:communityRows`).
- **Local Premium закрепы** [fork] (AyuGram): серверные лимиты не мешают
  локальному закрепу; реальный пин синхронизируется отдельным механизмом
  (`tgstore/local_pins.go`).
- **Локальный «Archive and Mute»** [fork]: поведение
  `archive_and_mute_new_noncontact_peers` на аккаунтах без Premium
  (`tgstore/local_archive_mute.go`).
- **Массовое чтение папки работает от полного снимка диалогов** [own
  уточнение]: при неполном кеше требуется один полный проход обоих списков
  прежде, чем «Прочитано» станет доступно (`tgstore/folder_read.go`) —
  tdesktop работает по своим always-полным индексам.

Пометки [branch]: в доступных несмерженных ветках (codex/vibecode,
claude/*, animation-switches, better-chats) изменений списка чатов не
обнаружено; упоминаемые в задании фиксы скелетонов/скролла из neon/vibecode
в локальных клонах не найдены — см. раздел агента по веткам.

Честность: поведение папок/архива проверено по коду и тестам; живые вызовы
`messages.updateDialogFilter*`, `chatlists.*`, `toggleDialogPin`,
`reorderPinnedDialogs` на реальном аккаунте не проверялись (позиция
`docs/PLAN.md` сохранена). Техдолг внутри готовых пунктов — в отдельном
документе.

---

## 3. История и отображение сообщений

История сообщений — самая проработанная часть KomaruGram-Go. Пузыри с
группировкой одного автора, ответы и цитаты с переходом, реакции с постановкой,
служебные действия текстом, закреп-бар, темы форума, спойлеры, выделение,
альбомы, кружки, опросы, кастомные эмодзи и поиск по кешу — всё покрыто и
в основном доведено до поведения tdesktop 7.3.1. Главное, чего не хватает:
полоса непрочитанного, подарки и розыгрыши как полноценные сообщения
(покрыты только текстовой заглушкой действия), платежи, и открепление в
закреп-баре. Медиа-слой (вьювер, альбомы, плееры) описан в отдельных разделах;
здесь — слой отображения истории.

### Покрытие

| Фича | Статус | Origin | Комментарий |
|---|---|---|---|
| Пузыри и группировка одного автора | ✅ | [td] | Стиль пузырей — [fork] materialgram: `bubbleJoin`/`joinGap` в `internal/messenger/ui/history_bubble.go`: окно 15 минут, аватар и имя — по одному на группу; Saved Messages группирует по пересылке. |
| Галочки и статус отправки | ✅ | [td] | Отправляется/ошибка/повтор: `internal/messenger/ui/history_send.go`, `send_state.go`; черновик бота (`Streaming`) и локальный `Sending` рисуются там же. |
| Служебные сообщения текстом действия | ✅/🟡 | [td] | Порт `prepareServiceTextForMessage`: `localization.Service` (+ `service.go` в `internal/messenger/tgstore`): 26 видов действий — join/leave, смены названия и фото, pin, звонки, group call, screenshot, TTL, темы, boost, обои, game score, no_forwards, suggest photo, web_view_data, community, paid messages. Не хватает подарков/розыгрышей/платежей — см. ниже. |
| Цитаты-ответы с переходом | ✅ | [td] | Пузырь-ответ ведёт к сообщению; скачок — `internal/messenger/ui/history_jump.go`, анимация кольца (`history_jump_ring_test.go`). Свернутые цитаты в тексте — `quoteBlock` в `history_text_blocks.go`. |
| Пересланные и заголовки пересылок | ✅ | [td] | «Переслано от…» с аватаркой и переходом (`history_bubble.go`, `forward_open_test.go`). |
| Реакции: показ, постановка, список | ✅ | [td] | `internal/messenger/ui/reactions.go`, меню-полоса и список поставивших (`getMessageReactionsList`); двойной клик — быстрая реакция. Постановка вживую не проверялась. |
| Просмотры и подпись канала | ✅ | [td] | `Views`, `PostAuthor` в `model/history.go` → футер пузыря. |
| Закреплённая полоса | 🟡 | [td] | `internal/messenger/ui/pinned_bar.go` (`history_view_pinned_bar.cpp`): сегменты, крестик, клик-цикл. Нет: открепление и правый клик (следующий закреп); поведение `pinnedShown` — только вниз по списку. |
| Треды, комментарии, форумы | ✅/🟡 | [td] | Полоса комментариев — `comments.go`; список тем, General, поиск по темам и тредам — `forum.go`, `forum_search.go`. Нет: создание/закрытие/правка тем как действий UI, вид «вкладками». |
| Спойлеры и удаление «Танос» | ✅ | [td]+[android] | Базовое поведение спойлеров — [td]; частицы с пылью и эффект «Танос» при удалении — [android] (`spoiler.go`, `spoiler_dust.go`, `media_spoiler.go`; удаление — `history_leave.go` по `model.ErasedMessages`, `docs/PORT_ANDROID_EFFECTS.md`). |
| Выделение текста и сообщений | ✅ | [td] | `history_selection.go`; выделенные диапазоны, счётчик, действия над выделением. |
| Контекстное меню сообщения | ✅ | [td] | `history_menu.go`: `menuActions` — ответ, правка, копирование, ссылка, опрос, пересылка, удаление, выбор, перевод, повтор, сохранение; порядок пунктов повторяет tdesktop. |
| Переход к сообщению, якоря, кеш высот | ✅ | [td]+[own] | Переходы и якоря — [td] (`Store.Reveal` → `history.go`); кеш высот в SQLite — [own]: `internal/messenger/historycache/heights.go` (среды рендера, профили строк); спаны непрерывности — `spans.go`. |
| Медиа в пузырях | ✅ | [td] | Альбомы (`model/albums.go`), стикеры/Lottie/WebM, custom emoji (`emoji_drawn.go`), кружки (`history_round.go`), файлы, опросы с голосованием (`history_poll.go`, `history_poll_votes.go`), кнопки-ссылки ботов. |
| Живые обновления (edit/delete/reactions) | ✅ | [td] | Апдейты из `updates.getChannelDifference`/updates: `internal/messenger/historycache/updates.go`; пересчёт строк, `ContentRevision`. |
| Мгновенный просмотр (Instant View) | ✅ | [td] | Кнопка IV под превью и окно статьи: `web_preview.go`, `article.go`, `article_*.go`; tdesktop — `iv/iv.cpp` (`RICH_TEXT.md`, stage 6). |
| Web-превью ссылок | ✅ | [td] | Карточка с фото/названием/описанием и цветом отправителя — `web_preview.go` (`HistoryView::WebPage`). |
| История правок, режим призрака, фильтры | ✅ | [fork] | `edits.go` (AyuGram), сохранение удалённых, фильтры регэкспами — те же части, что описаны в «Приватности». |
| Повтор сообщения | ✅ | [fork] | `menuActions` → `actionRepeat`; порт пункта AyuGram `AddRepeatMessageAction` (`ayugram/.../ayu/ui/context_menu/context_menu.cpp`). |
| Сохранение сообщения как HTML | ✅ | [fork] | `rich_html.go` — экспорт rich-сообщения, аналог materialgram `iv_rich_message_html_export`. |
| Непрочитанная полоса (unread bar) | ❌ | — | В tdesktop есть (`history_view_unread_bar.cpp`), у нас нет ни полосы, ни «N новых». |
| Подарки как сообщения (MediaGiftBox) | ❌ | — | tdesktop рисует gift box для Premium-кода, звёзд, TON, призов и StarGift с наклейкой и апгрейдом (`history_item.cpp`, `MediaGiftBox`); у нас StarGift — текстовая строка (`localization/service.go`, `ServiceStarGift`), Premium-код/TON — вообще ничего. |
| Розыгрыши (giveaway) | ❌ | — | `MessageActionGiveawayLaunch`/`GiveawayResults` не обрабатываются (`tgstore/service.go`); tdesktop показывает их текстом. |
| Платежи (payment sent/recurring) | ❌ | — | `MessageActionPaymentSent*` не обрабатываются; в истории появятся как пустые «Служебные сообщения». |
| Переводы GRAM в истории | ✅ | [td] | `MessageActionGramTransfer` → `model.ServiceGramTransfer`; отдельная карточка в `ui/history_service.go`. |

### Чего нет по сравнению с tdesktop 7.3.1

- **Полоса непрочитанного.** В tdesktop над первым непрочитанным рисуется
  разделитель («Непрочитанные сообщения», `history_view_unread_bar.cpp`);
  у нас его нет, непрочитанное видно только по списку чатов.
- **Подарки и розыгрыши.** `MessageActionGiftPremium`, `GiftCode`, `GiftStars`,
  `GiftTon`, `PrizeStars`, `MessageActionStarGift(Unique)` в tdesktop
  отображаются карточками-«подарками» (стикер, отправитель, сообщение,
  кнопка апгрейда); у нас StarGift сведён к строке «…отправил(а) вам подарок
  на N звёзд», остальные — пусто.
- **Платежи.** Оплата ботов (`payment_sent`, recurring) — только сырой текст
  «Служебное сообщение», без сумм.
- **Управление темами форума из чата.** Создать, закрыть, переименовать тему
  или переключить вид на вкладки нельзя — только чтение и поиск
  (`forum.go`, `forum_search.go`).
- **Открепление и правый клик по закреп-бару** (переключение закрепов
  есть, меню — нет).
- **Мелочи меню:** «Выделить до…» по shift-клику в tdesktop работает иначе
  (последовательное выделение диапазона у нас есть только кликом).
- **Медиа под спойлером в истории.** Раскрытое спойлером медиа в самой
  ленте у нас не показывается: спойлер снимается в превью и во вьювере
  (`media_spoiler.go`), а не на месте сообщения, как у tdesktop.

### Наши отличия от tdesktop

- **Кеш высот и якоря [own].** Высоты и профили строк хранятся в SQLite
  (`historycache/heights.go`) и переживают перезапуск; tdesktop пересчитывает
  разметку на лету. Переход к сообщению (`Store.Reveal`) защищён от
  устаревших страниц.
- **Эффект «Танос» при удалении [android]** — `history_leave.go` по
  `model.ErasedMessages`, `docs/PORT_ANDROID_EFFECTS.md`; у tdesktop его нет.
- **Сохранение удалённых и правок [fork].** Удалённые чужие сообщения остаются
  в кеше с пометкой «🧹», правки — с историей версий (`edits.go`); tdesktop
  удалённое стирает.
- **Фильтры сообщений [fork].** Скрытие сообщений по регэкспам и от
  заблокированных — поверх обычной ленты.
- **Экспорт сообщения в HTML [fork].** Пункт меню сохраняет rich-сообщение
  как HTML (`rich_html.go`).
- **Повтор сообщения [fork]** — пункт контекстного меню, порт AyuGram.
- **Локализация действий [own].** Тексты действий собираются на лету из
  каталога (`localization/service.go`), а не готовыми строками — подход наш,
  само поведение — [td]; тот же каталог отдаёт действия и для графика
  комментариев.
- **HTML-виджеты в истории [branch].** Несмерженная ветка `html-widgets`
  добавляет виджеты поверх rich-текста; в main их нет.

---

## 4. Композер и отправка

Слой композера (поле ввода, всё, что отправляется) — самая плотная часть проекта: только
в `internal/messenger/ui/` около 10 файлов `composer*.go` суммарно на ~4600 строк, плюс
`internal/messenger/sendfiles` (правила того, «что чем станет»: альбомы, пересжатие фото,
чистка метаданных), `internal/messenger/tgstore/composer.go` (~820 строк, вся цепочка
`messages.*` для отправки), голосовые — `pkg/voice` (ffmpeg-захват, волна, Opus). Ядро
поведения перенесено из Telegram Desktop и проверено; живые проверки в основном сделаны
на Windows и Linux/X11.

### Покрытие

| Фича | Статус | Происхождение | Комментарий и пути |
|---|---|---|---|
| Текст и форматирование | ✅ | [td] | `composer_format.go` (+488 стр.): жирный/курсив/подчёркнутый/зачёркнутый/моно, ссылки, спойлеры; панели форматов, `formatShortcuts` (Ctrl+B/I/U/K и пр.), `shiftEntities` держит сущности при правке текста. Ядро — `setLink`, `toggleFormat`, `fieldRuns`. Не хватает: тег `<u>` рендерится, но кнопки над полем (td `ui::AttachControls`) — только фото/файл. |
| Собственные статьи/разметка (код, формулы, цитаты, свой instant-view для .md) | ✅ | [own] | `docs/RICH_TEXT.md` — все 8 стадий закрыты. В bubbles: блоки кода с подсветкой (`internal/messenger/codehighlight`), цитаты с переходом, LaTeX через RaTeX (wasm в wazero). У tdesktop этого слоя нет. Серверный Telegram instant view и веб-превью — нет, см. ниже. |
| Custom emoji в поле ввода | ✅ | [own]+[td] | `internal/messenger/ui/composer_emoji_test.go`: пиксельный тест `TestComposerDrawsCustomEmojiPixels` рендерит поле с custom emoji (`COMPOSER_VIEW=custom-emoji`); LOCAL_PREMIUM хранит локальные наборы. |
| Вставка файлов и drag&drop | ✅ | [td] | `composer_paste.go` (Ctrl+V: файлы → картинка → текст, как у td), `drop.go` — две зоны сброса (документы / фото), как `fileDrop` td. |
| Окно отправки файлов | 🟡 | [td] | `composer_send_files.go` (1107 стр.): сетка/строки, подпись, «Сгруппировать», «Отправить как файлы», «Высокое качество», спойлеры на медиа, порядок альбома перетаскиванием (`composer_send_files_order_test.go`). Чего нет против td `boxes/send_files_box.cpp`: отправка по расписанию, «без звука», счётчик символов (`history_view_characters_limit`), правка группы (смена «фото ↔ файл») до отправки, `attach_bot_downloads`. Ключевое поведение покрыто. |
| Правила альбомов tdesktop | ✅ | [td] | `internal/messenger/sendfiles/sendfiles.go`: `MaxAlbum=10`, GIF уходит отдельно, музыка — своим альбомом, фото → 1280/2560 (высокое качество) q94, картинка длиннее 1:20 → файлом. `photo.go`, `exif.go`. |
| Метаданные (EXIF) | ➖ | [own] | У td EXIF не чистится. У нас JPEG без пересжатия теряет EXIF/XMP/IPTC/GPS (`sendfiles/exif.go`); MP4 уходит без `udta`/`meta`/XMP с нулём `mvhd`/`tkhd`/`mdhd`. Не сделано: WebM/MKV-теги, GoPro `gpmd`, дорожки телеметрии. Файлы «как есть» — как в Telegram. |
| Правка своих сообщений | ✅ | [td] | `composer_edit.go` (528 стр.): «Правка» в меню или ↑ в пустом поле; сущности сохраняются; Escape откатывает поле к черновику. Медиа сообщения правятся через просмотрщик (`viewer_edit_send.go` → `tgstore.ReplaceMedia`, `api_editing.cpp`-аналог). В кеше хранится история правок чужих (таблица `edits`), правка своих — в поле ввода, как у td. |
| Черновики (облачные) | ✅ | [td] | `composer_cloud_draft.go` + `tgstore/cloud_drafts.go`: `messages.saveDraft`/`updateDraftMessage`, черновик виден другим устройствам; очистка черновика при отправке — только если черновик ещё совпадает с отправленным снимком; список чатов показывает черновик. |
| Подтверждение отправки | ✅ | [fork] | `composer_confirm.go` — по AyuGram: вопрос перед отправкой стикера/GIF, настраивается отдельно для стикеров и GIF. |
| Голосовые | ✅ | [own] | `pkg/voice` + `composer_voice.go`: ffmpeg-захват (PulseAudio/PipeWire → ALSA; DirectShow; AVFoundation; Haiku), уровень, отмена (✕/Escape), Opus/OGG с волной (`DocumentAttributeAudio`, 100 полос 5 бит). Без ffmpeg микрофон открывает выбор аудиофайла. «Закреплённая» запись — как у td. Проверено вживую мейнтейнером на Windows, Linux (Wayland) и Haiku (VirtualBox); на macOS захват с микрофона не реализован — проверять нечего. Синтетика `lavfi` остаётся в тестах. |
| Кружки (видеосообщения) | ❌ | — | Кружки только проигрываются; записать их из композера нельзя. |
| Отправка GRAM из чата | 🟡 | [td] | Пункт меню вложений открывает диалог перевода пользователю с опубликованным адресом кошелька (`ui/composer_wallet.go`, `tgstore/wallet_chat.go`). Есть спонсируемые Telegram переводы (раздел 14). |
| Боты: клавиатуры, команды, inline | 🟡/❌ | [td]/— | `bot.go`: reply-клавиатуры и кнопки сообщений есть, меню команд с автодополнением по «/» есть (`layoutCommands`, `MatchCommands`), WebView-кнопки (`WebViewInline`) открывают Mini Apps. Inline-режим ботов («@bot запрос» в любом чате) не сделан — `MessagesGetInlineBotResults` используется только для GIF-поиска и внутреннего lookup-бота. |
| Чек-листы | ✅ | [own] | Показ и переключение задач в bubble (`history_poll.go`), отправка: заголовок + до 30 задач (`tg.InputMediaTodo`), лимит 30 задач в `model/composer.go`. |
| Повтор (+1) | ✅ | [fork] | `history_actions.go`: `canRepeat`/`repeat` — «Повторить» шлёт сообщение ещё раз в тот же чат, как AyuGram Repeat; через общий outbox. |
| Очередь отправки / автоповтор | ✅ | [own] | `docs/LOCAL_PREMIUM.md` «Outbox»: устойчивая очередь (`outbox`/`outbox_files` в БД аккаунта), переживает потерю связи и перезапуск, 5 попыток с растущим интервалом, `random_id` на попытку — дублей не бывает; ошибка навсегда — сообщение остаётся в истории с меткой и меню «повторить/удалить». |
| Отмена/удаление своих сообщений | ✅ | [td] | `history_actions.go`/`history_menu.go`: удаление выбранного и своих сообщений, как у td; отмена неудавшей отправки не убирает уже поставленную в очередь поставку (`docs/LOCAL_PREMIUM.md`). |
| ТТЛ-кнопка, «прикрепить ссылку» и прочее из td-композера | ❌ | — | Кнопка таймера автоудаления, `history_view_ttl_button`, обработчик веб-страниц (`history_view_webpage_processor`), «предлагаемые варианты» (`history_view_suggest_options`), AI-кнопка и панель пересылки td — не переносились. |

### Чего нет по сравнению с tdesktop 7.3.1

По убыванию важности для повседневного пользования:

1. **Отправка по расписанию и «без звука»** — прямо признано в PLAN.md «не сделано».
2. **Inline-режим ботов** — набор «@bot …» в поле любого чата не ищет по ботам; работает только поиск GIF через inline-бота в панели вкладок и внутренний lookup-бот.
3. **Запись кружков** — только просмотр.
4. **Счётчик символов и лимит** (`history_view_characters_limit`) — поле не показывает остаток до 4096.
5. **Кнопка автоудаления (TTL)** в композере, панель «предлагаемых вариантов» и AI-кнопка td.
6. **Превью ссылки при наборе** — у tdesktop превью показывается прямо в поле во время набора (webpage_processor); у нас превью прикладывает сервер к отправленному сообщению и история его рисует (см. раздел 3), но при наборе в композере его нет.
7. **Меню бота над полем** (td `history_view_bot_menu_button`) — команды доступны, отдельной кнопки-меню бота у поля нет.

### Наши отличия от tdesktop

- **EXIF-чистка** [own]: `sendfiles.stripJPEGMetadata` стирает EXIF (в т.ч. GPS), XMP, IPTC, APPn и хвост за концом картинки у JPEG, уходящего без пересжатия; MP4 уходит без `udta`/`meta`/XMP и с нулевыми временами в `mvhd`/`tkhd`/`mdhd`. У tdesktop фото/видео уходят как есть.
- **Rich text и статьи** [own]: блоки кода с подсветкой, формулы (RaTeX в wasm), Instant View, `.md`-просмотрщик, копирование как HTML, движок статей в bubble (`article*.go`) — всего этого в композере tdesktop нет.
- **Устойчивая очередь outbox** [own]: отправка переживает обрыв связи и перезапуск, частично принятые группы не дублируются.
- **Подтверждения отправки стикеров/GIF** [fork]: из AyuGram, отдельные тумблеры.
- **Повтор (+1)** [fork]: из AyuGram.

---

## 5. Медиа и звук

Плеер, просмотрщик, аватарки, декодеры: что KomaruGram-Go делает со звуком и
картинкой против Telegram Desktop 7.3.1. Проверено по коду с обеих сторон;
разница подходов названа прямо.

### Плеер: голосовые, кружки, музыка

- **Голосовые** ✅ [own]: запись через внешний `ffmpeg` (`pkg/voice`,
  PulseAudio/PipeWire → ALSA, DirectShow, AVFoundation), Opus/OGG c волной
  из 100 полос по 5 бит (`pkg/voice/voice.go: WaveformBars`); воспроизведение
  — встроенное: `pkg/opus` (libopus в wasm) → `pkg/audio` → oto. Скорость
  1×/1,5×/2×, «прослушано» (`messages.readMessageContents`), волна
  сохраняется в кеш (`model.WaveformKeeper`). Пузырь постоянной ширины,
  как в tdesktop (`history_view_document.cpp`); ширины по длительности нет.
  Вживую (мейнтейнер): Windows, Linux (Wayland) и Haiku (VirtualBox); на macOS захват микрофона не реализован — проверять нечего. Синтетика `lavfi` остаётся в тестах.
- **Музыка** ✅ [own]: стерео везде в конвейере (`audio.Frame`), 5.1
  сворачивается по ITU-R BS.775 (`pkg/audio/downmix.go`), ресэмплинг —
  полифазный sinc с окном Кайзера, 96 отводов, 90 дБ подавления
  (`pkg/audio/resample.go`); темп — свой overlap-add с поиском стыка
  (`pkg/audio/stretch.go`, как SoundTouch без зависимости). FLAC/WAV через
  dr_libs, MP3 через dr_mp3, M4A через fdk-aac — всё в wasm (`pkg/drdec`);
  «Vorbis и прочее» — во внешнем плеере. Длинный MP3 (55 минут, 79 МБ)
  не замораживает окно: источник читается с запасом 150 мс (`audio.pump`),
  перемотка без таблицы кадров — шагами по 200 с звука (`drdec.seekSpan`).
  Техдолг: мгновенная перемотка докачанного MP3 вторым декодером
  (`exact`) — не сделано, тик в PLAN не закрыт.
- **Мини-плеер над чатом** ✅ [td]: один на окно, не на страницу чата;
  ▶/⏸, ⏮/⏭ по голосовым и трекам одного чата, громкость — вертикальный
  ползунок с порогом 0,66, тремя значками (`media_player_volume_controller.cpp`
  поведение воспроизведено). Не сделано: перемотка с полосы, повтор и порядок
  воспроизведения, плавающее окно (в PLAN — техдолг).
- **Кружки (видеосообщения)** ✅ [own]: свой вид сообщения
  (`model.MessageRound` по `DocumentAttributeVideo.RoundMessage`), круг
  240 dp, без пузыря, как в tdesktop (`maxVideoMessageSize`,
  `history_view_gif.cpp`). Кольцо перемотки по краю, протяжка по кругу;
  звук — тот же плеер, что у голосовых; кадры H.264 (`pkg/h264`, модуль
  скачивается) идут за звуком, пока кружок на экране. Кружок без звуковой
  дорожки играет в тишине своей длины; файл грузится целиком перед началом.
  **Не сделано против tdesktop:** плавающий кружок при уходе сообщения
  с экрана, беззвучный автоповтор в чате, расшифровка. У tdesktop это есть
  (`media_player_float.cpp`); у нас — нет, честно помечено ❌.
- **Внешний плеер** ✅ [own]: mpv, VLC или окно браузера Mini Apps
  (`pkg/player`: MPV/VLC/Chromium-Kind, IPC вместо перезапуска аргументами);
  на Windows 7 mpv недоступен (`pkg/player/supported_windows.go`, нужен
  8.1+ из-за SHCORE.dll) — остаётся VLC или браузер. Без ffmpeg и внешнего
  плеера звук есть только у голосовых и кружков в окне.
- **Браузерный плеер** ✅ [own]: наш собственный подход — окно Chromium
  под Mini Apps работает как плеер (IPC-канал, управление через
  `pkg/player/chromium.go`); фича была разработана в ветке
  `feat/chromium-player` и уже слита в main.

### Видео в чате и просмотрщике

- Подход честно разный: у tdesktop видео декодируется нативным ffmpeg
  внутри окна (`media/streaming`, `media_video_frames.cpp`), у нас — внешний
  процесс ffmpeg (`pkg/video`), кадры которого Gio рисует сам; между ними
  нет ничего общего, кроме поведения на экране.
- Просмотрщик (`internal/messenger/ui/viewer*.go`, ~25 файлов): фото и
  видео из чатов, зум и блюр (`viewer_zoom.go`), GIF и WebM
  (`viewer_gif.go`, `viewer_webm.go`), истории (`viewer_stories.go`),
  серверная галерея постранично с «N из M» из `count` ответа.
  Превью ссылки при наборе в композере не показывается (у tdesktop это webpage_processor); в истории превью и instant view есть — см. раздел 3.
  H.264 сам — кадр остаётся серым, файл уходит во внешний плеер или
  конвертируется (диалог спрашивает «MP4 или файлом», как в tdesktop при
  неподдерживаемом видео). Форматы, которые не играют без FFmpeg: MP4/MOV
  с HEVC, MKV, AVI, WebM c VP9 без модуля (`pkg/vp9` скачивается отдельно),
  GIF — играют (`pkg/gif.go` → `pkg/video/gif.go`).

### Аватарки

- **Просмотр фото профиля** ✅ [td]: клик по аватарке (заголовок чата,
  форум, страница профиля) открывает просмотрщик с крупной картинкой
  (`InputPeerPhotoFileLocation` + `Big`); страницы по `max_id`, «N из M» —
  точное число из `count`; ссылки обновляются по одному фото
  (`photos.getUserPhotos(offset −1, max_id …)`). Два фото сверх списка
  tdesktop (публичное `fallback_photo` и личное `personal`) у нас тоже
  открываются, но нумерация на одно меньше — расхождение помечено в коде.
- **Видеоаватарки** ✅ [td]: `tg.Photo.VideoSizes` (самое большое,
  как в tdesktop) играет поверх фото по кругу; в той же песочнице, что GIF;
  в редакторе и без декодера остаётся фото. Ускорение кадров — в ветке
  gio-faster (см. обзор веток), сама видеоаватарка давно в main.
- **Смена/удаление/«Сохранить в Избранное»** — у нас: смена и удаление
  своего фото через `photos.uploadProfilePhoto` / `photos.deletePhotos`;
  «Сохранить в Избранное» ✅ [td]: действие `editSaved` редактора
  просмотрщика (`internal/messenger/ui/viewer_edit.go`, `editActions`) —
  «Save to Saved Messages» отправляет фото/медиа в свой чат
  («Saved Messages», `editTarget` → `v.savedChat()`), не через
  `messages.saveGif`.
- **Редактор аватарок** 🟡 [own]: обрезка и поворот есть
  (`internal/messenger/photoedit`: crop, rotate, flip), стикеров-масок и
  градиентной рамки нет — у tdesktop они есть.

### Декодеры: wasm против нативного ffmpeg

| Что | tdesktop 7.3.1 | KomaruGram-Go | Статус |
|---|---|---|---|
| Звук (Opus/AAC/MP3/FLAC) | нативный ffmpeg в процессе | wasm-декодеры (`pkg/drdec`), модуль скачивается | ✅ эквивалент, кроме M4A (не проверен) |
| Видео H.264/VP9 | нативный, кадры в окне | внешний ffmpeg, кадры через Gio; H.264 — `pkg/h264` (wasm), VP9 — `pkg/vp9` (wasm) | 🟡 подход иной, поведение то же |
| GIF/TGS | нативный | `pkg/tgswebm` (wasm) | ✅ |
| Кружки | нативный + float | в окне, без float | ❌ плавающего кружка нет |
| Ограничение памяти чужому файлу | есть | `program.StartLimited` (`pkg/video/limit.go`) | ✅ |

➖ Собственный путь декодирования — ограничение: без FFmpeg HEVC/MKV и
видеоаватарки без модулей не играют (серый кадр); всё скачивается
(`vpxdec/vpxenc/opusdec/drdec.wasm.zst`). Это осознанный обмен: изолировать
чужой код в песочнице против скорости нативного ffmpeg.

### Загрузка медиа и офлайн-кеш

- `pkg/dcpool`: пул загрузок с медиа-адресов домашнего DC, клиент на каждое
  соединение, `downloadFile` с прогрессом; докачка при проигрывании —
  `MediaStream` читает файл по частям, остальное идёт впереди.
- Офлайн-кеш: `internal/messenger/historycache` (SQLite+FTS5) хранит
  сообщения и волны; медиа-файлы кеша — `pkg/video/cache.go` (LRU по
  размеру и времени). Посчитанная волна — `model.WaveformKeeper`, второй
  раз файл не нужен.
- Техдолг (одна строка): WebM/MKV-теги и дорожки телеметрии (GoPro `gpmd`)
  не чистятся; лимиты кеша не настраиваются.

### Не проверено вживую (из PLAN)

Кружки на настоящих машинах (только виртуалка Windows); живое проигрывание
на Linux; M4A-декодер (модуль скачивается отдельно, патенты на AAC);
рендер-тесты пройдены (переменные вида `AUDIO_PNG_DIR`),
на Linux прогнал мейнтейнер).

---

## 6. Поиск

Поиск закрыт по всем четырём направлениям: глобальный (чаты, каналы, посты,
медиа по разделам), поиск по чату в обе стороны со счётчиком «N из M» и
подсветкой, поиск по форуму и тредам, офлайновый поиск по FTS5-индексу кеша.
Переход к найденному идёт через `Store.Reveal` с загрузкой истории вокруг
сообщения. Чего главного нет против tdesktop 7.3.1 — фильтров «от автора» и
«по типу» в поиске по чату, поиска по дате (календаря) и списка контактов
(`contacts.getContacts` не вызывается — люди ищутся только `contacts.search`
по имени). Общий вывод: серверная часть поиска шире среднего клиента
(включая платную квоту постов), офлайновая — шире tdesktop, у которого
локальный поиск — только по загруженным в памяти сообщениям; устарели в
PLAN.md фильтры поиска (их и не переносили) и детали, но не суть.

### Покрытие

- ✅ **Глобальный поиск** [td]. `tgstore.Store.Search` (`tgstore/search.go:77`),
  запрос — `model.SearchQuery` (текст, раздел, глобально/локально) из панели
  списка чатов (`ui/search.go:30`, `searchPanel`; Ctrl+F —
  `shortcuts/shortcuts.go:56` `app.search`). Ответ — `contacts.search`
  (`search.go:380`) плюс `messages.searchGlobal` (`search.go:539`) страницами
  по 40 с курсором сервера (`offsetRate`/`offsetPeer`/`offsetID`); ввод
  устаканивается 300 мс (`searchDelay`), новый запрос отменяет прежний
  (`st.gen`). Разделы — `model.SearchSections` (`model/search.go:29`): чаты,
  каналы, посты, фото, видео, ссылки, файлы, музыка, голосовые (кружки в
  голосовых, как у tdesktop). У tdesktop — поиск списка чатов и сообщений
  (`dialogs/dialogs_widget.cpp`, `data/data_search_controller.cpp`
  `PrepareGlobalMediaRequest`).
- ✅ **Посты и платная квота** [td]. Раздел «Посты» спрашивает
  `channels.checkSearchPostsFlood` (`search.go:171`), остаток бесплатных
  поисков за день показывается, платный поиск ждёт запроса
  (`SpendPostsSearch`, `search.go:105`); у tdesktop то же —
  `dialogs/dialogs_search_posts.cpp:323` (`CheckSearchPostsFlood`,
  `setAllowedStars`).
- ✅ **Поиск по чату в обе стороны** [td]. `tgstore.Store.SearchChat`
  (`search.go:551`) — `messages.search` страницами по 50; при подключении
  оффлайн — страница из FTS-индекса кеша. Экран — `ui/chat_search.go`:
  поле поверх шапки, найденное новее первым, кнопки «к более раннему и
  позднему», Enter — к более раннему, счётчик «N из M» (`counter`,
  `chat_search.go:239`; `model.ChatSearchPage.Count`), найденное тонируется
  на 1,5 с (`highlightTime`, `chat_search.go:36`). У tdesktop — поиск в шапке
  (`history/view/history_view_top_bar_widget.cpp`) и переходы кнопками по
  углам (`history_view_corner_buttons.h`).
- ✅ **Поиск по форуму и тредам** [td]. `tgstore.Store.SearchForum`
  (`tgstore/forum_search.go:26`) — `messages.search` по всему форуму, темы
  найденного приходят в ответе и показываются строками тем; поиск в шапке
  темы и комментариев идёт по треду (`top_msg_id`, `search.go:553`); хэштег —
  `ui/history_entities.go:304` `searchTag`. Как у tdesktop
  (`dialogs/dialogs_search_tags.cpp`); проверено вживую в демо (PLAN.md:558).
- ✅ **Хэштеги и cashtag** [td]. Клик по хэштегу ищет его в чате, где кликнули
  — тема и комментарии поста включены (`ui/history_entities.go:304-312`);
  `bot_command`, `bank_card`, дата и timestamp из той же строки — свои
  действия. У tdesktop хэштег из лички ищет по всем чатам, из темы — по всему
  форуму (`dialogs/dialogs_search_tags.cpp`).
- ✅ **История поиска (недавние чаты)** [td]. `ui/search_recent.go`:
  пока ничего не введено — чаты, выбранные из результатов раньше, последний
  первым, до 48, под заголовком «Недавние» с «Очистить» после вопроса; правый
  клик убирает один или все. Хранится в зашифрованном кеше аккаунта
  (`model.RecentChats`); у tdesktop — `Data::RecentPeers` (`data/data_session.h`).
- ✅ **Переход к найденному** [td]. `model.MessageRevealer.Reveal`
  (`model/search.go:114`) грузит историю вокруг сообщения; для поста и темы —
  своя страница с подгрузкой треда; `RevealFirst` открывает самый старый
  конец. У tdesktop — `HistoryItem` по `MsgId` из результата поиска.
- ✅ **Офлайновый поиск по FTS5** [own]. `historycache/search.go:27`
  (`sqlite3.AutoExtension(fts5.Register)`) — каждый коннект получает FTS5;
  таблица `message_text` (`fts5(body, content='', contentless_delete=1,
  tokenize='unicode61 remove_diacritics 2')`, `search.go:70`) заполняется
  триггерами от любых изменений, партиями по 2000 (`searchBatch`), версия
  схемы пересобирает индекс (`searchVersion`). Запрос: каждое слово — целым
  словом или началом, кавычки держат синтаксис FTS5 вне запроса
  (`matchQuery`, `search.go:159`); индексируется текст, имена файлов и
  музыки, заголовок, сайт и адрес предпросмотра ссылки (`searchText`), Ё
  складывается в Е. Разделы локально: чаты — по заголовкам сохранённых
  (`tgstore.searchLocal`, `search.go:263`), медиа — по типам и ссылкам
  (`search.go:288-296`), посты — никогда (серверные). У tdesktop локальный
  поиск — по загруженным в памяти сообщениям (`dialogs/dialogs_widget.cpp`),
  офлайнового поиска по всей истории нет.
- ✅ **Поиск по @username и t.me** [td]. `usernameQuery` (`search.go:420`)
  распознаёт имя с `@`, без него и по ссылке t.me; точное совпадение ставится
  первым, среди нескольких имён пользователя и заниженных каналом — чат
  разрешается `contacts.resolveUsername` с кешем ответа на сессию
  (`exactUsername`, `search.go:476`). У tdesktop разрешение — тоже, но
  порядок ответа `contacts.search` не всегда ставит имя первым
  (`search.go:390` — комментарий в нашем коде).
- ➖ **Список контактов** — ❌. `contacts.getContacts` не вызывается нигде;
  люди и чаты находятся только `contacts.search` по имени
  (`searchContacts`, `search.go:377`). У tdesktop глобальный поиск берёт
  контакты и `TopPeers` без запроса по сети.

Найденные сообщения в историю не сохраняются — правило «Found messages are
not saved» (`tgstore/forum_search.go:22`, `search.go:549`) — и у tdesktop так
же; наш кеш, который помнит удалённое и правки, в результаты поиска не
попадает. `docs/CHAT_FOLDERS.md` описывает поиск папок, не это.

### Чего нет по сравнению с tdesktop 7.3.1

1. **Фильтры «от автора» и «по типу» в поиске по чату** — ❌. `MessagesSearchRequest`
   (`search.go:584`) шлёт только текст, пир и курсор; from-user и тип медиа не
   выбираются, и «N из M» считается по всем типам. У tdesktop —
   `dialogs/dialogs_search_from_controllers.cpp` (участник или его «от имени»)
   и типы `Storage::SharedMediaType` в `data/data_search_controller.h`
   (`PrepareSearchFilter`).
2. **Поиск по дате (календарь)** — ❌. `MinDate`/`MaxDate` в наших запросах не
   ставятся; нет календаря с плотностью сообщений по дням. У tdesktop —
   `data/data_search_calendar.cpp` (`SearchCalendarController`).
3. **Список контактов и поиск людей отдельно от чатов** — ❌ (см. ➖ выше):
   у tdesktop контакты открываются списком и ищутся до чатов
   (`contacts.getContacts`, TopPeers в списке).
4. **Поиск внутри «избранного» и «сохранённого» наравне с чатами** — 🟡:
   сохранные чаты ищутся как чаты по заголовку, отдельной вкладки у tdesktop
   нет.
5. **Подсветка вхождений внутри найденного сообщения** — 🟡: сообщение
   тонируется целиком (`highlightTime`), слова запроса не подсвечиваются
   в тексте; у tdesktop подсвечиваются вхождения
   (`history_view_search_*`).

### Наши отличия от tdesktop

- **Офлайновый поиск по всей истории** [own]: FTS5-индекс кеша ищет без сети
  по каждому сохранённому сообщению, включая удалённое (кеш его помнит) и
  правки (`historycache/search.go`); у tdesktop офлайн ищется только то, что
  загружено в память сессии.
- **Сложение Ё в Е при индексации** [own]: русские запросы находят и то, и
  другое (`searchText`, `historycache/search.go:44`); у tdesktop токенизатор
  ICU складывает только диакритику.
- **Хэштег ищет в чате, где кликнули** [own]: из темы — по треду, из
  комментариев поста — по ним; у tdesktop хэштег из лички уводит в поиск по
  всем чатам (`dialogs_search_tags.cpp`). Наш выбор — не терять контекст.
- **Имена пользователя разрешаются с кешем ответа** [own]: повторный поиск
  того же имени не ходит в сеть (`exactUsername`, `search.go:476`); у tdesktop
  каждый запрос разрешается заново.
- **Недавние чаты — в шифрованном кеше аккаунта** [td]: у tdesktop список
  тоже локальный, но открытый (`RecentPeers` в `data/data_session.cpp`);
  наш лежит в SQLite за Adiantum вместе с историей.

---

## 7. Профили, контакты и истории

Карточка профиля, контакты, истории (stories): что есть у KomaruGram-Go
против Telegram Desktop 7.3.1. Проверено по коду; PLAN.md устарел в двух
местах (см. «Расхождения»), в остальном подтверждён.

Вывод: карточка профиля «как у tdesktop» воспроизведена целиком; saved
music сделана (PLAN лгал «не начато»); истории — только просмотр чужих;
контакты без окна импорта; своего emoji-статуса установить нельзя.

### Покрытие

| Фича | Статус | Происхождение | Пути и комментарии |
|---|---|---|---|
| Карточка профиля «как у tdesktop» (info_profile_*) | ✅ | [td] | `internal/messenger/ui/profile_cover.go`: имя по центру под аватаром, фон — подарок статус-эмодзи (`tg.EmojiStatusCollectible`, `tgstore/profile.go:155`) или цвет профиля; до шести закреплённых подарков вокруг аватара (`PaymentsGetSavedStarGifts`, `tgstore/collections.go:112`); сзади — личный канал владельца. Размеры от tdesktop: его аватар 80 → наш `pageAvatarSize`; порядок подарков перемешивается при каждом открытии (`shuffledPlaces`). Соответствие у tdesktop — `info/profile/`. |
| Saved music (плейлист профиля, users.getSavedMusic) | ✅ | [td] | `tgstore/collections.go`: `SharedSavedMusic` → `UsersGetSavedMusicRequest`; песни — сообщения плейлиста (`savedMusicMessage`, ID −(i+1): у плейлиста нет сообщений, ключ песни — её место). Ссылка на файл и обложка обновляются через кеш (`ref/<id>`, `SavedMusicUser`). PLAN называл «не начато» — устарел, сделано. |
| Истории: просмотр чужих | ✅ | [td] | Кольцо непросмотренных на аватарке (`model.PeerStoryRing`, `ui/history.go:267,594`; источник `model.StorySource`, `app.go:755`); открытие `openStories` → `viewer.OpenStories(peer.ID, peer.Open)`. Свои истории соседей видны, как в tdesktop с 2023. |
| Истории: публикация своих | ❌ | — | В `ui/` нет ни редактора истории, ни отправки (`stories/send`, `uploadStory`, `media/stories/` у tdesktop); кольца только показывают и открывают. |
| Реакции на истории (stories.sendReaction) | ❌ | — | `PeerStoryRing` — только кольцо и просмотр; вызовов нет нигде. |
| Контакты: список и добавление | 🟡 | [td] | Чаты и peers из `contacts.getContacts`; отдельного окна «Контакты» с импортом (`contacts.importContacts`) нет — добавить человека можно только через поиск и открытие чата. |
| Контакты: заблокированные | 🟡 | [td] | Store-уровень есть: `contacts.getBlocked` фильтрам сообщений (`tgstore/blocked.go`, `blockedState` грузится один раз, ведётся `UpdatePeerBlocked`); UI управления блокировками нет — ни списка, ни кнопки «разблокировать» (`Blocked(peer) bool` только читается). У tdesktop — `boxes/` с управлением. |
| Редактирование профиля: имя и username | ✅ | [td] | `model.Username{Editable}` (`tgstore/profile.go:186`) — редактируемые имена отличимы от коллекционных. |
| Редактирование профиля: bio | ✅ | [td] | `model/profile.go`: лимит 70 (`MaxBioLength`), `ErrBioTooLong`, проверка `ValidateWith`. |
| Редактирование профиля: аватар | ✅ | [td] | `model.ProfilePhotoSetter` + `CanSetProfilePhoto` (`tgstore/profile.go`). |
| День рождения | ❌ | — | Нигде не встречается: ни поля, ни метода. |
| Подарки: отправка (payments.sendStarGift) | ❌ | — | Не вызывается нигде. |
| Подарки: просмотр сохранённых | ✅ | [td] | `PaymentsGetSavedStarGifts` (`collections.go:111`). |
| Бусты каналов (payments.boost) | ❌ | — | Не вызываются нигде. |

### Чего нет по сравнению с tdesktop 7.3.1

По убыванию важности для повседневного пользования:

1. **Свой emoji-статус** — установить нельзя: `account.updateEmojiStatus`
   в коде не вызывается ни разу; статус только отображается, прочитанный
   из `users.getFullUser` (`tgstore/profile.go:116,137`).
2. **Публикация своих историй** — ни редактора, ни отправки; реакции на
   истории тоже не отправляются.
3. **Окно «Контакты»** с импортом (`contacts.importContacts`) и
   управлением блокировками в UI.
4. **Отправка подарков и бусты каналов** — только просмотр сохранённых.

### Наши отличия от tdesktop

- **Обложка перемешивает подарки** [own]: порядок закреплённых подарков на
  карточке — случайный при каждом открытии (`shuffledPlaces`); у tdesktop
  порядок фиксированный.
- **Имен может быть несколько** [own]: `model.Username{Editable}` —
  коллекционные (`EmojiStatusCollectible`) и обычные имена различаются
  явно; у tdesktop имя одно.
- **Истории чужие — в кольцах** [td]: свои истории мы не показываем вовсе,
  у tdesktop они есть.
- **Общая информация о чате и участники** — см. раздел «Группы» (08),
  не дублируется здесь; пути: `internal/messenger/ui/profile_cover.go`,
  `row_profile.go`, `internal/messenger/tgstore/{profile,blocked,collections}.go`.

---

## 8. Группы и каналы: участники, права, администрирование

Управление группами и каналами — самый слабый слой клиента, и это честно
сказано в PLAN.md: пункты 5–6 «Администрирование групповых чатов/каналов»
стоят в «намеченном» с пометкой «требуется разведка». Что в коде реально
есть — вход и выход из чатов (с полной обработкой особых случаев), вход по
ссылкам-приглашениям с предпросмотром, чтение прав (`ChatBannedRights`,
админ-флаги, monoforum) и их соблюдение композером, счётчики участников и
онлайна, страница сведений с общими медиа и наша own-фича «Сообщества».
Чего нет — почти всё собственно администрирование: список участников,
бан/мут, назначение админов, редактор прав, ссылки-приглашения, заявки,
slow mode, admin log, статистика, жалобы. Клиент на сегодня — участник,
не управляющий; для повседневного чтения и общения этого хватает.

### Покрытие

| Фича | Статус | Origin | Комментарий |
|---|---|---|---|
| Вступление в чат/канал по кнопке | ✅ | [td] | `tgstore/membership.go`: `messages.addChatUser` / `channels.joinChannel`; кнопка вместо композера (`ui/membership.go`, `joinKey`: join_channel / join_group / apply_to_join_group, как в tdesktop). |
| Вступление по ссылке-приглашению | ✅ | [td] | `tgstore/links.go`: `messages.checkChatInvite` (предпросмотр: название, участники, «нужна заявка», платная подписка) и `messages.importChatInvite`; ошибки `INVITE_HASH_EXPIRED`, `USERS_TOO_MUCH`, `USER_BANNED_IN_CHANNEL` переведены (`joinError`). |
| Заявка на вступление (отправка) | ✅ | [td] | Флаг `JoinRequest` (`tgstore/history.go`) и `ErrJoinRequested` (`model/membership.go`); кнопка «Подать заявку» (`membership.apply`). |
| Рассмотрение заявок (список, приём/отказ) | ❌ | — | У tdesktop — `boxes/peers/edit_peer_requests_box.cpp`; у нас заявок не видно вовсе. |
| Выход из чата | ✅ | [td] | `PrepareLeave`/`LeaveChat` с диалогом-планом: владелец передаёт права (выбор преемника, `SuccessorID`), проверка, что план не устарел; выход с подтверждением из меню чата (`ui/chat_menu.go`, `ui/membership.go`). |
| Права на отправку: чтение и соблюдение | ✅ | [td] | `model/send_permissions.go` (`SendPermissions`: default + personal, `Until`), `tgstore/actions.go` (`bannedKinds` из `ChatBannedRights`); композер прячет недоступное и объясняет — `ui/composer_permissions.go`. Обновление по `updateChatDefaultBannedRights` (`tgstore/history.go`). |
| Права на отправку: управление | ❌ | — | Редактора прав нет; у tdesktop — `boxes/peers/edit_peer_permissions_box.cpp`. |
| Счётчик участников | ✅ | [td] | `ChatDetails.Members` (`model/details.go`), из `ParticipantsCount` (`tgstore/peer_metadata.go`, `profile.go`). |
| «N в сети» в шапке группы | ✅ | [fork] | Порт materialgram: `messages.getOnlines` раз в минуту, сервер считает всех — `ui/chat_online.go` (`groupOnline`). |
| Список участников и поиск по ним | ❌ | — | У tdesktop — `info/members/info_members_widget.cpp`, поиск и роли; у нас только счётчики, `messages.getParticipants` не вызывается. |
| Добавление участников | ❌ | — | `channels.inviteToChannel` / добавление ботов у tdesktop (`add_participants_box.cpp`); у нас можно вступить только самому (`messages.addChatUser` с `InputUserSelf`). |
| Бан/мут участника | ❌ | — | `channels.editBanned` у tdesktop (`edit_participant_box.cpp`); у нас нет. |
| Назначение админов и права админов | ❌ | — | `channels.editAdmin` у tdesktop (`edit_peer_permissions_box.cpp`); у нас админ-права только читаются для своих возможностей (`r.Admin`, `r.Post`, `r.Delete` в `tgstore/actions.go`). |
| Ссылки-приглашения (создание, отзыв, список) | ❌ | — | `messages.exportChatInvite`, отзыв и админские ссылки у tdesktop (`boxes/peers/edit_peer_invite_link*.cpp`); у нас только вход по чужой ссылке. |
| Смена названия/фото/about/типа чата | ❌ | — | `edit_peer_info_box.cpp`, `edit_peer_type_box.cpp` у tdesktop; у нас сведения только читаются. |
| Slow mode | ❌ | — | Ни таймера, ни ожидания перед отправкой; у tdesktop счётчик и блокировка есть (`_peer->slowmodeSecondsLeft()`, `history_widget.cpp`). |
| Admin log (recent actions) | ❌ | — | `channels.getAdminLog` у tdesktop (`edit_peer_info_box.cpp`, `history_view_chat_section.cpp`); у нас нет. |
| Статистика канала | ❌ | — | `stats.getBroadcastStats` и графики у tdesktop (`statistics/`); у нас нет. |
| Групповые звонки | ❌ | — | Только служебные сообщения о начале/конце/расписании (`ServiceGroupCall*` в `localization/service.go`); войти или увидеть панель звонка нельзя. |
| Обсуждение (linked chat, комментарии) | 🟡 | [td] | Комментарии к постам открываются тредом (`comments.go`), флаг `HasDiscussion` читается; привязать/отвязать группу обсуждения нельзя (`edit_discussion_link_box.cpp` у tdesktop). |
| Жалобы (report) | ❌ | — | `report_messages_box.cpp` у tdesktop; у нас ни чата, ни сообщения не пожаловаться. |
| Сведения о чате (read-only) | 🟡 | [td] | Описание, usernames (включая collectible), счётчики, дата-центр фото, общие медиа-вкладки (`shared.go`: photos/videos/files/music/links/voice/gifs/polls/saved, серверные индексы, как в tdesktop). Неактивная collectible-ссылка видна и без правки, контурным чипом. Своего канала — порядок ссылок (Links order): включение/выключение collectible-юзернейма и их порядок перетаскиванием (`ui/shared_usernames.go`, `channels.toggleUsername`/`reorderUsernames`), как активирует привязанный с Fragment. Нет: участников, реакций чата, приглашений. |
| Прямые сообщения канала (monoforum) | ✅ | [td] | Запись в канал без вступления и переход к чату direct messages — `r.Monoforum`, `DirectMessagesID` в `tgstore/actions.go`, композер — `ui/composer_permissions.go`. |
| Сообщества как один чат | ➖ | [own] | Чаты сообщества (`communities.togglePeerLink`) можно свернуть в одну строку списка (`Chat.Collapsed`, переключатель «Show as One Chat» — `ui/community.go`); tdesktop и Android показывают их только раздельно. |

### Чего нет по сравнению с tdesktop 7.3.1

- **Вся админ-работа из клиента:** бан/мут/ограничения участников, назначение
  админов и их прав, рассмотрение заявок, редактирование прав чата
  (`edit_peer_permissions_box.cpp`), slow mode, admin log, статистика,
  рассылки прямых сообщений как админ-действие.
- **Список участников** с ролями, поиском и действиями по участнику — вместо
  него счётчик «N участников» и «M в сети».
- **Ссылки-приглашения как объект управления:** создать, отозвать, посмотреть
  список, ограничить срок/количество/заявки.
- **Редактирование сведений чата:** название, фото, описание, публичность
  (username), «показывать администратора в сообщениях», видимость истории.
- **Жалобы** на чаты и сообщения, **передача владения** как отдельный сценарий
  (кроме его части в диалоге выхода).
- **Групповые звонки** даже на уровне просмотра участников звонка.

### Наши отличия от tdesktop

- **Сообщества, свёрнутые в один чат [own].** Группа, канал и боты сообщества
  скрываются за одной строкой списка (`ui/community.go`); страница сообщества
  перечисляет их с типами доступа (joined / viewable / requestable / hidden —
  `model/community.go`, типы по логике Telegram для Android).
- **«N в сети» по серверному счётчику [fork].** Считаем через
  `messages.getOnlines` всех, а не только загруженных участников — поведение
  materialgram, у tdesktop счётчик строится по загруженному списку.
- **Monoforum/прямые сообщения канала [td].** Чтение и отправка в прямые
  сообщения канала поддержаны наравне с tdesktop.
- **Оценка даты регистрации по ID [own]** — не про группы, но видна в сведениях
  чата рядом с DC (`model/details.go`, `RegisteredAround`); у tdesktop
  аналога нет.

---

## 9. Боты, Mini Apps и глубинные ссылки

Кнопки и клавиатуры ботов закрыты хорошо: callback с индикатором ожидания и
тостами, reply-клавиатура с одноразовыми и скрываемыми раскладками, «Запустить»,
команды, меню-кнопка — поведение совпадает с tdesktop. GIF-поиск через
inline-бота, заданного серверной конфигурацией, тоже эквивалентен tdesktop.
Главные дыры: **inline-режим «@бот запрос» целиком** (панель результатов над
полем, `switch_inline`), оплаты, игры, кнопки `request_phone/geo/poll` и
`url_auth`, общий запуск главного приложения бота из меню вложений и по
ссылкам `t.me/бот/приложение`. Mini Apps работают через Chromium (CDP),
Firefox 140+ (WebDriver BiDi) или Edge WebView2 на Windows. Покрытие
протокола пока уже, чем у tdesktop. Глубинные ссылки покрывают базу (имя, пост, тема,
`t.me/c/`, наборы, приглашения, `tg://user?id=`), остальное — в браузер.

### Покрытие

- ✅ **Callback-кнопки** — [td]. `messages.getBotCallbackAnswer`
  (`internal/messenger/tgstore/bot.go:PressButton`): тост с ответом, ссылка из
  ответа идёт в обычное подтверждение, `BOT_RESPONSE_TIMEOUT` — тост
  «молчит», «…» на кнопке, пока бот думает (`ui/bot.go:pressButton`); кнопка
  «копировать» (`InlineButtonTypeCopy` — шире, чем у tdesktop desktop-меню).
  Сверено с кодом: даже alert-ответ идёт тостом, не окном (`ui/bot.go:botUpdate`).
- ✅ **Reply-клавиатуры** — [td]. `ReplyKeyboardMarkup` под композером,
  «×» прячет до новой, `ReplyKeyboardHide` и одноразовая убираются
  (`model/bot.go:ActiveKeyboard`, `ui/bot.go:layoutKeyboard`).
  🟡 `placeholder` клавиатуры разобран в модель, но не показывается в поле.
- ✅ **«Запустить» и команды** — [td]. Кнопка «Запустить» в пустом чате бота
  (`ui/bot.go:layoutStart`, `/start`), меню команд из `users.getFullUser` →
  `BotInfo.Commands` с дополнением по «/…» (`tgstore/bot.go:BotInfo`,
  `model.MatchCommands`); клик отправляет команду. 🟡 только в чате с ботом,
  команды в группах не подсказываются (`ui/bot.go:layoutCommands` требует
  `p.kind == model.KindBot`).
- ✅ **Меню-кнопка бота** — [td]. `BotInfo.MenuButton` с URL у поля ввода,
  открывает Mini App через `messages.requestWebView`
  (`ui/bot.go:layoutBotMenu`); показывается только в непустом чате (в пустом —
  «Запустить»). `BotMenuButtonDefault` (открыть команды) не различается.
- ✅ **Inline: GIF-поиск** — [td]. Панель GIF ищет через inline-бота из
  `tg.Config.GifSearchUsername` (по умолчанию `@gif`) и отправляет результат
  `messages.sendInlineBotResult` — тот же путь, что у tdesktop
  (`tgstore/composer.go:174–230, 625`; tdesktop:
  `chat_helpers/gifs_list_widget.cpp:943`).
- ➖ **Inline-режим «@бот запрос»** — ❌ как режим: панели результатов над
  композером нет, `KeyboardButtonSwitchInline` остаётся выключенной кнопкой
  (`tgstore/convert.go:inlineButton`); у tdesktop —
  `inline_bots/inline_results_widget.cpp`. Inline-вызовы у нас ходят только
  внутри клиента: GIF-поиск и поиск пользователя по ID (ниже).
- ✅ **Mini Apps: запуск** — ➖ подход. Кнопки `WebView`/`SimpleWebView` под
  сообщением, в клавиатуре и меню-кнопка просят ссылку
  `messages.requestWebView`/`requestSimpleWebView` (платформа `tdesktop`,
  `themeParams` из цветов окна). Бэкенды запуска: Chromium и Microsoft Edge
  по CDP, Firefox 140+ и форки (LibreWolf, Waterfox, Zen Browser) по WebDriver
  BiDi, на Windows — также нативный Edge WebView2
  (`pkg/miniapp/{browser,cdp,bidi,webview2_windows}.go`). Пункт Telegram
  Wallet может открывать главное приложение кошелька через
  `messages.requestMainWebView`, если собственный экран кошелька недоступен
  в store (`ui/app.go`, `tgstore/webapp.go`).
- ✅ **Mini Apps: протокол** — 🟡. Работают: `web_app_close`,
  `open_link`, `open_tg_link` (в подтверждение ссылки), `request_theme`,
  `request_viewport`, `setup_main_button`, `setup_back_button` (кнопки рисует
  страница), `data_send` (`messages.sendWebViewData`, приложение закрывается),
  продление `messages.prolongWebView` (`miniapps/run.go:83–129`). Отказы
  вместо заглушек: `invoke_custom_method` → `METHOD_INVALID`,
  `request_write_access`/`request_phone` → `cancelled`, `open_popup` →
  `popup_closed` пустой, `read_text_from_clipboard` → `null`.
- ✅ **Вход через Telegram в браузере Mini Apps** — [td/ta]. Виджет
  oauth.telegram.org, встроенный страницей доверенного сайта (fragment.com),
  или сама страница/Mini App шлёт `oauth_request`: сперва пустой (поддержка?)
  — клиент отвечает `oauth_supported {version:1}`, затем со ссылкой
  (`tg://resolve?domain=oauth&startapp=…`). Клиент спрашивает Telegram
  `messages.requestUrlAuth` с `in_app_origin` верхнего фрейма, показывает
  подтверждение (домен, бот, «разрешить писать», телефон, устройство/IP),
  `messages.acceptUrlAuth`/`declineUrlAuth`, результат
  (`urlAuthResultAccepted`, у fragment — `tgauth://confirm`) уходит
  спрашивавшему фрейму как `oauth_result_confirmed` (`miniapps/oauth.go`,
  `tgstore/urlauth.go`, подтверждение — отдельным окном поверх браузера, как окно паники — `ui/urlauth_window.go`). Fallback без моста:
  переход страницы на `t.me/oauth?startapp=…` ловится по навигациям фрейма,
  результат открывает то же окно. Сверено с кодом Android
  (`BotWebViewContainer.oauth_request`, `OAuthSheet`) — у tdesktop есть
  только deep-link-путь `tg://oauth` (`boxes/url_auth_box.cpp`). Кнопки
  `url_auth` в сообщениях — по-прежнему нет (ниже). Origin фрейма называет
  браузер, а не страница; ответ уходит только туда же (`pkg/miniapp`: события
  несут фрейм и origin, `SendTo` сверяет). Живо проверено: вход на
  fragment.com с реальным аккаунтом, в Chromium и в Firefox 161 на Windows
  (где firefox.exe — лаунчер, перепорождающий браузер: дерево держится
  Job-объектом, жизнь моста — по BiDi-соединению).
- ❌ **Mini Apps: остальное из PLAN** — не сделано: общий запуск главного
  приложения из меню вложений, ссылки `t.me/бот/приложение`
  (`startapp` — не разбираются, `ParseTelegramLink` отдаёт их браузеру),
  `CloudStorage`, настоящий `showPopup`, буфер обмена, шапка/цвета окна,
  вторая копия окна одного приложения (профиль занят). PLAN здесь актуален.
- ✅ **Браузер и его профили** — [own]: автоматический выбор или конкретный
  бэкенд в настройках, профили «не хранить / на приложение / общий на
  аккаунт», учёт snap/flatpak-путей (`pkg/miniapp/browser.go`,
  `ui/settings_browsers.go`). Доверенный сайт открывается в браузере Mini
  Apps, а список сайтов редактируется в настройках (`ui/webapp.go`,
  `ui/settings_trusted_sites.go`).
- ✅ **Глубинные ссылки: база** — [td]. Внутренний обработчик по клику в
  сообщении (`ui/tglinks.go:resolveTelegramLink`, парсер
  `model/tglink.go`): имя чата/канала, пост, `username/topic/post`,
  `t.me/c/канал/пост` (и тема), `addstickers`/`addemoji`, приглашения
  `+hash` и `joinchat` (окно вступления или заявка `Request`), папки
  `addlist`, `tg://user?id=` (доступ-hash добирается через inline-бота —
  `tgstore/user_lookup.go` [own]), `username.t.me`. Поиск — известные пиры,
  затем `contacts.resolveUsername` (`tgstore/links.go`).
- ❌ **Глубинные ссылки: остальное** — `?start=` бота парсится
  (`model/tglink.go:usernameLink`), но не передаётся (`ResolveUsername` его не
  принимает; PLAN честен). Платные приглашения (`SubscriptionFormID`,
  флаг `Paid`) уходят в браузер (`ui/tglinks.go:takeTelegramLink`). В
  браузер же: `share`, `proxy`/`socks`, тема/обои, `setlanguage`, `login`,
  `passport`, `invoice`, `boost`, `msg`/`iv`, `contact`, `nft`, media
  timestamps (`model/tglink.go:reservedPaths`; полный набор tdesktop —
  `core/local_url_handlers.cpp:1779–1949`). Регистрации обработчиков
  `tg://`/`t.me` в ОС нет ни в коде, ни в пакетах `dist/` — ссылка из другого
  приложения до клиента не доходит; единственный путь снаружи — флаг
  `-proxy` (`cmd/messenger/main.go`).
- ❌ **Оплаты, игры** — нет: `MessageMediaInvoice`/`MessageMediaGame` даже не
  разбираются в `tgstore/convert.go`, checkout-бокса нет (tdesktop:
  `payments/payments_checkout_process.cpp`).
- ❌ **Кнопки с данными** — `request_phone`, `request_geo`, `request_poll`,
  `url_auth` и callback с паролем: рендерятся выключенными «action» или
  получают тост «нужен пароль» (`tgstore/convert.go:539–541`,
  `model/bot.go:ErrBotPassword`, `ui/bot.go:353`); подтверждения url_auth
  нет (tdesktop: `boxes/url_auth_box.cpp`).
- 🟡 **Информация о боте** — профиль бота показывает имя, username и `About`
  из `users.getFullUser` (`tgstore/profile.go:122`); отдельной страницы «что
  умеет бот» с описанием, списком команд и правкой (для админа) нет — команды
  живут только в меню композера. У tdesktop — карточка бота в профиле
  (`info/profile/…`, `boxes/…`).

### Чего нет по сравнению с tdesktop 7.3.1

1. **Inline-режим «@бот запрос»** в любом чате: панель результатов над
   полем, отправка результата, `switch_inline` в текущем и других чатах —
   нет совсем.
2. **Оплаты**: инвойсы как сообщения, checkout со Stripe/SmartGlocal,
   платные подписки, звёзды (`payments/`, `boxes/send_credits_box.cpp`).
3. **Игры**: медиа-игры, счёт, открытие в webview.
4. **Главное приложение произвольного бота** из меню вложений и ссылки
   `t.me/бот/приложение?startapp=…` (`data/data_bot_app.cpp`).
5. **Кнопки `request_phone`/`request_geo`/`request_poll` и `url_auth`** —
   работают у tdesktop, у нас выключены.
6. **`CloudStorage`, `showPopup`, буфер обмена** внутри Mini Apps —
   отвечаем отказом (см. протокол выше).
7. **`?start=` и широкий набор путей глубинных ссылок** (share, proxy,
   тема, язык, passport, boost, invoice, iv/msg, media_timestamp…), плюс
   регистрация схем в ОС.
8. Мелочи: placeholder клавиатуры, команды бота в группах, alert-ответ
   окном (у нас тост), `BotMenuButtonDefault`, `addtheme`/`addstyle`,
   вторая копия окна одного Mini App.

### Наши отличия от tdesktop

- **Выбор бэкенда Mini Apps** [own]: внешний Chromium открывается с
  `--app`, для Firefox используется `userChrome.css`. На Windows
  WebView2 создаёт собственное окно приложения. События страниц и
  всплывающих окон проходят через общий мост `pkg/miniapp`.
- **Поиск пользователя по числовому ID** [own]: `tg://user?id=` без известного
  access-hash добирается через inline-запрос к боту-справочнику
  (`tgstore/user_lookup.go`); у tdesktop такого пути нет.
- **Кнопка «копировать текст»** у inline-кнопок (`InlineButtonTypeCopy`) —
  поддержана, у tdesktop 7.3.1 в контекстном меню ботов такого действия нет.
- **Отказы с объяснением** для неподдержанных web_app-методов
  (`METHOD_INVALID`, `cancelled`) вместо молчаливых заглушек [own].
- **GIF-поиск как вкладка панели вложений**, а не в строке эмодзи-панели,
  с локальными сохранёнными GIF поверх [fork] (AyuGram-подход), отправка —
  `messages.sendInlineBotResult` [td].

[branch]: в доступных несмерженных ветках изменений ботов/Mini Apps/ссылок не
обнаружено.

Честность: сверено с кодом поведение кнопок, клавиатур, команд, GIF-поиска,
моста Mini Apps и парсера ссылок. На реальных ботах и реальных Mini App не
проверялось (позиция `docs/PLAN.md` сохранена): `requestWebView`,
`getBotCallbackAnswer`, платные и игровые сценарии. Техдолг — в отдельном
документе.

---

## 10. Настройки, приватность, данные, уведомления, прокси

Что у KomaruGram-Go есть в этих категориях против Telegram Desktop 7.3.1.
Проверено по коду; PLAN.md — отправная точка, но местами устарел.

### Структура настроек

Наши разделы (`internal/messenger/ui/settings*.go`): Оформление
(`settings_look.go`: тема, акцент, прозрачность, блюр), Анимации
(`settings_animations.go`), Чаты (`settings_chats.go`), Эмодзи
(`settings_emoji.go`: свои наборы), Шрифты (`settings_fonts.go`),
Фильтры (`settings_filters.go`: регэкспы), Папки (`settings_folders.go`),
Архив и глушение (`settings_archive_mute.go`), Язык (`settings_language.go`:
пакет с сервера, свои переводы), Видимость (`settings_ghost.go`),
Уведомления (`settings_notify.go`), Меню (`settings_menus.go`), Mini Apps
(браузер, режим хранения и доверенные сайты), О программе
(`settings_about.go`, `assets/dependencies.txt`).

У tdesktop секции — `settings/` (main, chats, privacy, advanced, language,
data storage, calls, notifications, devices…); состав шире (см. «Чего нет»).

### Приватность

- **Ghost mode** ✅ [fork] (из AyuGram): что аккаунты рассказывают о себе
  — переключатели Keep (`preferences.go:397–416`); по умолчанию всё
  рассказывается, как у Telegram, режим On прячет.
- **Фильтры сообщений** ✅ [own]: регэкспы (`settings_filters.go`) —
  у tdesktop этого нет.
- **Режим стримера** ✅ [fork]: окна скрываются от захвата экрана, где
  платформа позволяет (`preferences.go:92–94`); на Windows 7 — нет.
- **Приватный режим (скрытие контента)** ✅ [fork].
- **Скрытие значков форков** ✅ [own].
- **Privacy rules (account.setPrivacy)** ❌ целиком: кто видит телефон,
  фото, «был(а) в сети», пересылки, звонки — правил в UI нет; есть только
  чтение прав чата (`ChatBannedRights`) для сокрытия композера.
- **Список заблокированных с UI** ❌: store знает (`contacts.getBlocked`,
  `Blocked(peer) bool`), экрана нет.
- **Passcode** — см. раздел 1, здесь не дублируется.

### Уведомления

`internal/messenger/notify`: Linux/FreeBSD — freedesktop
(`org.freedesktop.Notifications`, звук подсказкой `sound-name`), Windows —
balloon в трее (тост на 10+). В настройках — карточки-переключатели
(`settings_notify.go`): desktop, sound, name, text, private, groups,
channels, all_accounts. **Исключений по отдельным чатам нет** — в PLAN
значилось «намечено», в коде не появилось. Звук — только вкл/выкл, файлов
выбрать нельзя. У tdesktop — облачные настройки уведомлений по чатам;
у нас всё локальное.

### Данные и память

`docs/DATA_AND_STORAGE.md` (план фаз 0–7 по Android; фаза 0 — замеры
`STORAGE_PROBE`) — **сделана**: офлайн-кеш SQLite+FTS5, волны и медиа в
кеше (`model.WaveformKeeper`, `pkg/video/cache.go`), хранилище Mini Apps
на выбор (`miniapp.Storage`: Ephemeral / PerApp / Shared). **Автозагрузки
медиа нет** — медиа качается только при проигрывании или по запросу;
правил «типы/размеры/сети» нет. **Лимитов кеша нет** — только строка
в техдолгах. **Сетевой статистики нет**. Очистка — через раздел «Данные»
окна про настройках; менеджера кеша как у tdesktop (`storage/settings`)
не строили.

### Прокси — ➖ у нас больше видов

`internal/messenger/proxy`: **MTProto** (секрет: hex или ссылка
t.me/proxy, `tg://proxy`), **SOCKS5** (с логином-паролем), **Telegram over
WebSocket** (наш собственный транспорт [own]: `wss://`, домен с
поддоменами `kws{n}`, порт 443 — там, где адреса Telegram режут, веб-клиент
проходит, а наш клиент — тем же путём). Есть пинг (DC-2, 8 с,
`proxy/ping.go`) и список прокси с переключением. У tdesktop — только
SOCKS5 и MTProxy, два вида; WebSocket-транспорта у него нет ➖.

### Язык, горячие клавиши, «О программе»

- **Язык интерфейса** ✅: пакет скачивается с сервера (`langpack`),
  свои переводы и строки AyuGram (`ayu_*`) поверх; у tdesktop — свои
  переводы, выбираемые из списка.
- **Горячие клавиши** ✅: `docs/KEYBOARD_SHORTCUTS.md`.
- **О программе** ✅: `settings_about.go` + `assets/dependencies.txt`.

### Резюме

1. Скелет настроек свой и плотный: 14 файлов `settings_*.go`, всё локальное.
2. Приватность — сильнее tdesktop в двух местах (фильтры-регэкспы, режим
   стримера, ghost mode), слабее в главном: правил `account.setPrivacy` и
   экрана блокировок нет.
3. Уведомления — базовые, без исключений по чатам и без выбора звука.
4. Данные и память — кеш есть, управления (лимиты, автозагрузка,
   статистика) нет.
5. Прокси — шире, чем у tdesktop (три вида против двух), наш WebSocket —
   собственное преимущество.

**Неясности:** не проверено вживую — freedesktop-уведомления на FreeBSD и
balloon на Windows 7; поведение WebSocket-транспорта на реальных «резаных»
сетях

---

## 11. Платформы и системная интеграция

Как клиент живёт в операционной системе: окна и их эффекты, трей и
уведомления ОС, один экземпляр процесса, автозапуск, глобальные хоткеи,
обработчик протокола `tg://`, автообновление, сборки и доставка. Наша
графика — свой Gio-стек (Direct3D 11 на Windows, EGL/GLES на X11, Metal на
macOS, OSMesa/llvmpipe на Haiku), у tdesktop — Qt на платформенных слоях
`platform/{win,linux,mac}`. Уведомления здесь — только системная сторона;
настройки показа — в разделе «Уведомления» (раздел 10).

### Покрытие

- ✅ **Трей** [td]. `internal/tray/tray.go`: StatusNotifierItem через DBus на
  Linux и FreeBSD (`tray_sni.go`, меню XML на 398–401, поля OverlayIcon и
  AttentionIcon — пустые, счётчика непрочитанного на иконке нет), иконка
  области уведомлений на Windows (`tray_windows.go`), предмет Deskbar на
  Haiku (`tray_haiku.go`, обёртка над `internal/tray/haiku/trayhaiku.cpp`),
  нигде (`tray_other.go`) — всегда ErrUnsupported, включая macOS. Иконка
  открывает окна, меню: выйти и др.; клик по уведомлению открывает окно
  (`Options.Notified`, токен XDG-активации на Wayland). Закрытие в трей
  оставляет аккаунт в сети и обновления идущими; без трея закрытие
  последнего окна завершает процесс (README_FULL.md:282-289). Трея вживую в
  PLAN/README не отмечено; счётчика непрочитанного на иконке трея нет — у
  tdesktop на Windows иконка рисует счётчик непрочитанного
  (`platform/win/main_window_win.cpp:600`, `Core::App().unreadBadge()`).
- ✅ **Один экземпляр** [own]. `cmd/messenger/instance.go`: Unix-сокет
  `$XDG_RUNTIME_DIR/komarugram-go.sock`; где Unix-сокетов нет (Windows 7) —
  loopback с файлом `komarugram-go.port` и токеном (каждая программа машины
  стучится, файл читает только пользователь). Второй запуск будит первый из
  трея (`main.go:191`); при `-tdata` и работающем инстансе — отказ с просьбой
  выйти из трея (`main.go:210`). У tdesktop — именованный объект ядра
  `Global\<hash>-<GUID>` (`platform/win/specific_win.cpp:397`) и, на Linux,
  `Global\<hash>`-сокет (`platform/linux/specific_linux.cpp:590`) — то же
  поведение, другой механизм.
- ❌ **Автозапуск с системой** — нет у нас. У tdesktop есть: «Запускать при
  запуске системы» в настройках; флаги запуска `-autostart`,
  `-fixprevious`, `-cleanup` (`core/launcher.cpp:599-650`), на Windows —
  StartupTask из магазина, на Linux — `.desktop`-файл автозапуска, на flatpak
  — portal. У нас флага `-autostart` тоже нет.
- ❌ **Обработчик протокола tg://** — не регистрируемся ни на одной ОС. У
  tdesktop регистрацию делает установщик Windows (ключи реестра; в клоне
  SourceFiles кода регистрации не нашёл), на Linux — MIME-связи desktop-файла;
  у себя протокол открываем, если система сама подала ссылку (ссылки
  приложения открываются как обычные через подтверждение
  `internal/alert`), но за собой ничего не закрепляем.
- ❌ **Автообновление** — нет. Ни загрузки, ни проверки версии, ни
  самозамены. У tdesktop — `core/update_checker.cpp`,
  `Telegram/SourceFiles/_other/updater_{win,linux,osx}` и внешний апдейтер;
  у нас ни обновлятора, ни проверки, ни ключей обновлений.
- ✅ **Сборка и доставка** [own]. `-install`/`-uninstall` ставит программу в
  список систем, ярлыки и меню (Windows реестр, Linux `.desktop`), удаляет
  только своё и только с подтверждением (README_FULL.md:130-155). Пакеты:
  MSIX (`cmd/msix-build`: подпись, манифест, PRI-ресурсы), AppImage
  (`cmd/appimage-build`, рантайм AppImage скачивается), кросс-сборки
  Windows (`cmd/windows-build`, включая Windows 7 через go-legacy-win7 —
  Go, в котором всё легаси-АПИ вернулось; README_FULL/BUILD_WINDOWS7.md:10-38),
  Haiku (`cmd/haiku-build`, `messenger.rdef`, `cmd/messenger/haiku_env.go`,
  `haiku_dirs.go`); FreeBSD — кросс-сборка линкуется с портами
  (`docs/PLATFORMS.md:26-47`), запуска не обещано.
- ✅ **Окна: эффекты** [own]. `appwindow.Options`: `Transparent` (окно
  прозрачное там, где контент не рисует) и `BlurBehind` (блюр за окном).
  Windows: acrylic через недокументированный
  `SetWindowCompositionAttribute` (accent 4) у окна **без системной рамки**,
  чья клиентская область на 1 px уже окна, и своя рамка — заголовок с
  названием и кнопками (`appwindow/frame.go`); у окна с рамкой —
  `DwmEnableBlurBehindWindow`, рамка остаётся системной. Блюр не включается
  без «Эффектов прозрачности» в системе. Windows 7: с Aero-стеклом у окна с
  рамкой тоже блюр, но с Basic/Classic окно непрозрачно (`composes()`,
  `backdrop_windows.go:30`). Проверено вживую на Windows 10 21H2 (сборка
  19044, Tiny10, VirtualBox); на Windows 11 не проверялось, как и несколько
  мониторов с разным масштабом; белая линия в 1 px вдоль верха окна с блюром
  — часть системной рамки, которую закрывает наша рамка. Wayland: как на
  X11 — transparency через протокол, блюр за окном у композитора, свой
  кадр там, где блюр оставляет окно без системной рамки; вживую на Wayland
  и Windows не проверялось (PLAN.md:441,438). Полноэкранное (F11) и «поверх
  всех» (`TopMost`, `appwindow.go:60`) есть; несколько мониторов с разным
  масштабом не проверялись.
- ✅ **Скрытие из захвата экрана** [own]. `appwindow/capture.go`:
  `SetCaptureExcluded` — `SetWindowDisplayAffinity(WDA_EXCLUDEFROMCAPTURE)`
  на Windows (`specific_win.cpp:78`); на Linux и macOS — нигде, режима
  стримера для окон нет (у tdesktop тоже нет в клоне SourceFiles). Флаг не
  проверяет себя: «нужна проверка мейнтейнером на Windows» (PLAN.md:222).
- ✅ **Отчёты о падениях** [own]. `internal/crash`: `Guard` на горутинах,
  `CaptureFatal` — отчёт в `fatal.txt`, при следующем запуске уезжает в
  `panic-…-fatal.txt` и сообщается; до первого окна — системное окно
  (`internal/alert`). Каталог `crashes` и паники защищённых мест — то же.
  У tdesktop — свой репортер (`core/crash_reports.cpp`,
  `crash_report_window.cpp`); у нас — своя реализация, поведение то же.
- ✅ **Профилировщик** [own]. Отдельное окно: кадры/FPS, память, кеш, RPC
  (`-profile`, `docs/PROFILING.md`); у tdesktop — встроенная телеметрия и
  логи.
- ✅ **Горячие клавиши приложения** [td]. Пользовательские привязки команд
  (`internal/messenger/shortcuts`), области «app», «history», «viewer»;
  свободные хоткеи проверяются против KDE/portal — и **никогда не
  захватываются** (`shortcuts/system.go`), а у tdesktop глобальный менеджер
  хоткеев есть (`lib_base/base/global_shortcuts.h`, для групповых звонков).

Уведомления ОС — кратко (подробно — раздел 10): freedesktop Notifications на
Linux/FreeBSD, баллон-трей → тосты на Windows, команда `notify` на Haiku
(`internal/notify/`); клик по уведомлению открывает окно с токеном активации
на Wayland; на macOS уведомлений нет (`notify_other.go` строится в никуда).
Системный слой то же у tdesktop (`platform_notifications_manager_*`).

### Платформы: что реально проверено живьём

По README_FULL.md, PLAN.md и BUILD_*: **проверено живьём** — Linux/X11
(демо: блюр оверлеев, меню, тост, отправка файлов), Windows 10 21H2 (сборка
19044, Tiny10, VirtualBox: блюр и прозрачность окна, отправка файлов, трей
поведением), Windows 10 (голосовые), X11 (мини-аппы, закрепы, фильтры). **Не
проверялись**: Wayland вживую и на X11-пути на Wayland, Windows 11, macOS
(сборка возможна, требует кросс-тулчейна cgo; трей и уведомления на ней не
реализованы), Haiku вне демо, FreeBSD (кросс-сборка, запуск не обещан),
несколько мониторов с разным масштабом, Windows 7 вне стендов.

### Чего нет по сравнению с tdesktop 7.3.1

1. **Автозапуск с системой** — ❌ у нас, ✅ у tdesktop (настройка «Запускать
   при запуске системы», флаг `-autostart`, StartupTask Windows Store,
   desktop-автозапуск, portal autostart на flatpak).
2. **Регистрация обработчиком tg://** — ❌ у нас. У tdesktop регистрацию
   делает установщик; в клоне SourceFiles кода регистрации не нашёл.
3. **Автообновление** — ❌ у нас (см. выше); ✅ у tdesktop: checker + внешний
   updater на каждой ОС.
4. **Глобальные горячие клавиши** — ❌ у нас в смысле **захвата**: наша
   система хоткеев никогда не захватывает клавиши (проверка занятости —
   советы, не захват); у tdesktop глобальный менеджер хоткеев есть.
5. **Windows 7** — 🟡: собирается через go-legacy-win7 и живёт, но живых
   проверок мало (блюр/аэро — только стенды).

Техдолг закрытых пунктов — в отдельном документе.

---

## 12. API-слой: покрытие MTProto

У `feat/gram-wallet` (`4b6c97a`) **172** уникальных явных TL-вызова,
у `main` (`cc828d7`) — **148** по той же методике. В исходном обзоре
(`3ccc91e`) стояло **144**: счётчик брал только вызовы вида `api.Метод(...)`.
Эта выборка сейчас даёт 167. Пересчёт также учитывает четыре явных метода
загрузки и CDN через другие объекты и вызов `toncenter.performApiRequest`.

Ветка добавила **24 метода**: 17 в `wallet.*`, один в `toncenter.*`, три
для входа на сайтах (`messages.requestUrlAuth`, `acceptUrlAuth`,
`declineUrlAuth`), `messages.requestMainWebView` для Wallet Mini App и два
для публичных ссылок каналов (`channels.toggleUsername`, `reorderUsernames`).

### Методика

- **KomaruGram-Go.** Явные вызовы в `cmd/messenger/`, `internal/` и `pkg/`,
  за вычетом тестов. Сопоставляем имя Go-метода с TL-именем в сгенерированных
  методах `tg.Client` из gotd. Помимо `api`, сверены `API` в провайдере
  Toncenter и `CDN`, `Client`, `client`, `origin` в адаптерах скачивания.
  Внутренние вызовы gotd, например загрузка файлов на сервер, часть
  авторизации и цикл обновлений, в счётчик не входят. Служебные обёртки
  вроде `invokeWithTakeout` тоже за пределами счётчика.
- **Telegram Desktop.** Исходники релиза 7.3.1, включая `api.tl` из того же
  тега. Собираем имена из `request(MTPnamespace_Method(` в `SourceFiles/`
  и сверяем со схемой. Учитываются и вызовы через `_sender.request` с тем же
  синтаксисом. Другие формы вызова, например `MTP::Send`, этой выборкой
  пропускаются. Старое число 561 включало `help.getAppChangelog` из
  закомментированного вызова. В теге 7.3.1 схема содержит 850 функций
  **layer 230**; layer 229 был у gotd в исходной ветке клиента.

Воспроизведение из корня репозитория (Python 3, Git с PCRE, ripgrep).
Передайте путь к исходникам tdesktop **тега v7.3.1**. Для `cc828d7`
передайте каталог модуля gotd v0.162.0 (поле `Dir` в
`go mod download -json github.com/gotd/td@v0.162.0`).

```sh
python - 4b6c97a "$(go list -m -f '{{.Dir}}' github.com/gotd/td)" /path/to/tdesktop-7.3.1 <<'PY'
import re, subprocess, sys
from collections import Counter
from pathlib import Path

rev, gotd, desktop = sys.argv[1:]
def run(*args):
    return subprocess.check_output(args, encoding="utf-8")

names = {}
for path in (Path(gotd) / "tg").glob("tl_*_gen.go"):
    names.update(re.findall(r"^// (\w+) invokes method ([\w.]+)#",
                            path.read_text(encoding="utf-8"), re.M))
pattern = r"\b(?:api|API|CDN|Client|client|origin)\.([A-Z]\w*)\s*\("
calls = run("git", "grep", "-h", "-I", "-P", "-o", pattern, rev, "--",
            "cmd/messenger", "internal", "pkg", ":(exclude)*_test.go")
ours = {names[m] for m in re.findall(pattern, calls) if m in names}

source = Path(desktop) / "Telegram/SourceFiles"
tl = (source / "mtproto/scheme/api.tl").read_text(encoding="utf-8")
functions = set(re.findall(r"^([\w.]+)#", tl.split("---functions---")[1], re.M))
def requests(path):
    hits = run("rg", "--no-ignore", "-I", "-o", "-r", "$1",
               r"\brequest\(MTP([a-z]+_[A-Za-z0-9]+)\(", str(path)).splitlines()
    keys = {m.lower().replace("_", ".", 1) for m in hits}
    return {f for f in functions if f.lower() in keys}

td = requests(source)
print(len(ours), len(td), len(requests(source / "api")), len(functions), len(ours & td))
for methods in (ours, td):
    print(Counter(m.partition(".")[0] for m in methods))
PY
```

### Таблица по неймспейсам

| Неймспейс | У нас | У tdesktop (по шаблону) |
|---|---:|---:|
| messages | 78 | 166 |
| wallet | 17 | 22 |
| channels | 14 | 48 |
| account | 13 | 87 |
| chatlists | 11 | 9 |
| stories | 7 | 24 |
| contacts | 4 | 17 |
| photos | 4 | 5 |
| upload | 4 | 5 |
| users | 4 | 5 |
| auth | 3 | 12 |
| help | 3 | 17 |
| langpack | 3 | 5 |
| payments | 2 | 50 |
| communities | 1 | 9 |
| folders | 1 | 1 |
| fragment | 1 | 1 |
| toncenter | 1 | 0 |
| updates | 1 | 3 |
| Остальные | 0 | 74 |
| **Всего** | **172** | **560** |

В `SourceFiles/api/` отдельно получается 144 метода. В полной схеме
tdesktop 7.3.1 — 850 функций. Пересечение явных вызовов клиента с выборкой
из всего `SourceFiles/` — **151 метод** (≈27% выборки), в `main` — 130.
У клиента 21 метод за пределами этой выборки, у tdesktop в ней 409
методов без явного вызова у нас. Эти числа характеризуют совпадение
выборок исходников. Покрытие пользовательских сценариев описано в
соответствующих разделах: среди заметных пробелов остаются администрирование
чатов, звёзды и подарки, бизнес-аккаунты, звонки и публикация историй.

---

## 13. Ветки, не слитые в main

В main слита большая часть наработок; от работы поверх main остались три
ветки — `gio-faster`, `html-widgets` и `neon/vibecode` (состояние origin,
декабрь). Первые две — узкие: GPU-ускорение декодирования и HTML-виджеты;
третья собирает Windows-обвязку поверх `gio-faster` (мержит его). Прочие
ветки origin (`better-*`, `fix/*`, `feat/*`, `animation-switches`, `haiku-*`,
`win7-port`, `msix-package`, `local-premium-*`, `update-docs`, `ui-ux-improvements`,
`chat-layout`, `bugfixes`, `chore/*`) уже вошли в main и здесь не описываются.
Отдельно см. раздел [03] про историю — часть виджетов и анимаций из этих
веток относится к нему.

### gio-faster

47 коммитов поверх main (`git log main..origin/gio-faster`). GPU-ускорение
декодирования и отрисовки: декодирование GIF и видео на графической карте
(Direct3D 11 на Windows, Vulkan Video на Linux), масштабирование
картинок декодера на GPU вместо CPU, остановка хелперов декодера, пока окно
скрыто, и перенос расширения со стикерами на новый слой. Это покрытие
раздела «медиа» и «платформ»: эффектов на вид немного, но плавность
просмотра GIF/кружков и загрузка окна — заметно.

- Ключевые файлы: `pkg/video/` (row, memfile), `pkg/hwvideo/` (в т.ч.
  `vulkan_linux.go`), `pkg/resample/`, `pkg/sandbox/`; ветка Gio с
  изменённым выбором адаптера Direct3D 11.
- Готовность: 47 коммитов, диф ~14 тыс. строк; работа структурирована
  (коммиты-шаги, коммиты-планы), признаков брошенности нет. Vulkan-декодер GIF в коммит-сообщении назван «not yet built», но мейнтейнер проверил его вживую на Linux: работает и даёт реальный прирост — меньше лагов при прокрутке.

### html-widgets

13 коммитов (`main..origin/html-widgets`). HTML-виджеты в истории и движок
для них: песочница виджетов на wasm (`pkg/widget` — layout, жесты, хост,
валидатор), рендер twidget как в Telegram (`pkg/litehtml`), слой записи
кадров и ввода (`Record a widget's paint into ops…`, `Bring HTML widgets
alive…`). Это поведение-порт виджетов Telegram Web A/K, на main его нет.
Покрытие: разделы «история» (виджет как элемент ленты) и «платформы» (wasm
окружение).

- Ключевые файлы: `pkg/widget/` (host, gesture, render, validator,
  sdkpolicy), `pkg/litehtml/`, `pkg/quickjs/` — движок скриптов виджетов.
- Готовность: 13 коммитов поверх main, диф ~26 тыс. строк; работа по
  ветке шла слоями (sandbox → renderer → history), последний коммит —
  доводка анимаций и превью. Признаков незавершённости уровня TODO/«не
  готово» в сообщениях нет, но ветка не слита, и её диф поверх main
  не проверен на конфликты с последними правками истории
  (`message-animations`, `feat/chat-previews` в main).

### neon/vibecode

70 коммитов (`main..origin/neon/vibecode`), из них часть — то же, что
`gio-faster` (ветка мержит gio-faster и добавляет своё поверх). Ключевое:
Windows-обвязка — нативные WinRT-уведомления с круглыми аватарками, точка
непрочитанного и геометрия трея, заголовок окна в цвет темы, нативный
бэкенд Mini Apps на Edge WebView2, поддержка Zen Browser и Microsoft Edge,
атрибутация inline-@ботов, порт мультGPU-fallback и TPM-диагностики;
плюс исправления скелетонов/скролла, синхронизация настроек уведомлений
и «папки/архив». Покрытие: разделы «платформы» (Windows-обвязка), «список
чатов» (трей, скелетоны), «медиа» (VLC/mpv discovery).

- Ключевые файлы: `pkg/tray/`, `pkg/notify/` (WinRT), `pkg/miniapp/`
  (WebView2), `internal/messenger/ui/` (меню, скелетоны), `pkg/video/`.
- Готовность: 70 коммитов поверх main, диф ~18 тыс. строк; ветка содержит
  gio-faster целиком (мержит его), так что её слияние в main тянет и
  gio-faster. Последние коммиты — доводка уведомлений и иконок; признаков
  незавершённости в сообщениях нет.

### Сводка

| Ветка | Коммитов | Ключевые пакеты | Готовность на вид |
|---|---|---|---|
| `gio-faster` | 47 | `pkg/video`, `pkg/hwvideo`, `pkg/sandbox` | Доведённая, но несмерженная; Vulkan-путь GIF проверен мейнтейнером вживую на Linux |
| `html-widgets` | 13 | `pkg/widget`, `pkg/litehtml`, `pkg/quickjs` | Рабочая цепочка sandbox→render→history; диф поверх main не проверен на конфликты |
| `neon/vibecode` | 70 | `pkg/tray`, `pkg/notify`, `pkg/miniapp`, `ui` | Включает gio-faster целиком; последний мерж — синхронизация уведомлений и папок |

Веток с реальной работой поверх main — три; прочие ветки origin
(`message-animations`, `feat/chat-previews`, `feat/folders`, `bugfixes`,
`ui-ux-improvements`, `fix/*`, `better-*`, `haiku-*`, `win7-port`,
`msix-package`, `local-premium-*`, `chore/*`, `update-docs`, `chat-layout`,
`settings-refactoring`) уже вошли в main и в обзор не входят.

---

## 14. Money / Gram Wallet

- 🟡 **Просмотр** [td]. Ветка `feat/gram-wallet` загружает кошелёк при открытии
  Money через `wallet.getState`, `wallet.getTransactions` и `wallet.getNfts`.
  Видны баланс, адрес для копирования, состояние зашифрованного бэкапа,
  переводы и коллекционные предметы с постраничной загрузкой. Раздел
  реагирует на `updateWalletState` и восстанавливает чтение после
  переподключения. Мейнтейнер проверил баланс, историю переводов и
  коллекционные имена на реальном аккаунте. Отображение анонимного номера
  ждёт проверки на аккаунте с таким коллекционным предметом.
- 🟡 **Карточка в профиле** [td 7.5]. Данные приходят в `wallet_card` ответа
  `users.getFullUser`. Капсула опубликованного баланса под статусом
  открывает карточку с анимацией и размытием профиля
  (`ui/wallet_profile_card.go`). Доступны копирование адреса и баланса,
  просмотр и копирование QR-кода, переход в обозреватель и перевод, если
  он доступен. Тосты действий карточки рисуются поверх размытия
  (`ui/shared.go`) и могут оставаться видимыми после её закрытия.
  Порядок отрисовки тостов проверен мейнтейнером вживую.
- 🟡 **Фраза восстановления** [td]. «Ключи и бэкап» показывает фразу
  после подтверждения, если Telegram разрешает чтение зашифрованного
  бэкапа. Поддержан запрос облачного пароля. Расшифровка частей проверена
  на тестовых данных, показ фразы — на реальном аккаунте. Сверка слов с
  официальным клиентом и восстановление из фразы ещё не проверялись.
- 🟡 **Toncenter** [td]. WASM-движок использует
  `toncenter.performApiRequest` через основную MTProto-сессию аккаунта
  с фолбеком на прямой HTTPS (`wallet/toncenter.go`). Адаптер покрыт
  тестами с подставным MTProto-клиентом. Выделенная сессия Toncenter
  и поток `toncenter.getStreamingUrl` пока отсутствуют.
- 🟡 **TON Connect** [td/ta/webk]. Подключение кошелька к dApp со страницы
  браузера Mini Apps (fragment.com, gram.org): навигации страницы ловят
  ссылки `tc://connect`, `ton://connect`, `tg://ton-connect` и
  `t.me/sendgrams?startapp=tonconnect-…`, сессия создаётся на сервере
  (`wallet.tonConnectCreateSession`, манифест качает сервер), подтверждение
  — отдельным окном поверх браузера (как окно логина), пароль аккаунта
  экспортирует фразу, вывод ключа сессии, челлендж и запечатывание события
  `connect` (включая `ton_proof`) делает WASM-движок новыми биндингами,
  ответ уходит `wallet.tonConnectRegisterKey` +
  `wallet.tonConnectSubmitConnectResult`, страница возвращается на `ret`
  (`miniapps/wallet.go`, `tgstore/wallet_tonconnect.go`,
  `wallet/tonconnect.go`, окно — `ui/wallet_connect_window.go`). Отказ
  и закрытое без ответа окно закрывают сессию сервера
  (`wallet.tonConnectCloseSession`), ничего не подписывая — пароля у
  отказа нет, а WebK шлёт подписанный `connect_error` из уже
  разблокированного подписанта. Проверено вживую: fragment.com принял
  кошелёк реального аккаунта (Brave и Firefox на Linux, все ссылки
  перехвачены; окно попапа не открывается — `window.open` переопределён
  в шиме браузеров на протоколах, в WebView2 — `NewWindowRequested`).
  Сверено с кодом Android (`LinkManager.handleTc`,
  `GramWalletTonConnect`), WebK (`tonConnectWire.ts`, `tonConnect.ts`) и
  tdesktop (`wallet_ton_connect*`).
- 🟡 **Запросы подключённого dApp** [td/ta/webk]. Список сессий загружается
  через `wallet.tonConnectGetSessions`, входящие запросы — через
  `wallet.tonConnectGetPending`. Есть обработка `sendTransaction`,
  `signData` и `disconnect`, подтверждение или отказ в отдельном окне и
  отключение dApp из списка в Money (`tgstore/wallet_dapps.go`,
  `ui/wallet_dapp.go`, `ui/wallet_page.go`). Подтверждение входящего запроса
  на реальном аккаунте ещё ждёт проверки.
- 🟡 **Переводы и получение** [td]. Отправка mainnet с карточки Money,
  из меню вложений чата и с карточки в профиле, в том числе со
  спонсорством Telegram. В Money показаны условия и остаток бесплатных
  переводов; диалог получения показывает QR-код. Отдельное окно testnet
  документировано в [GRAM_WALLET_TESTNET.md](GRAM_WALLET_TESTNET.md).
  Отправку mainnet, включая спонсируемую, мейнтейнер проверил вживую.
- ❌ Курсы валют, изображения предметов, подробности переводов,
  расшифровка комментариев и управление бэкапом остаются за пределами
  этой реализации.

Деморежим показывает кошелёк и список подключённых dApp. Входящего
запроса Fragment и предложения уточнить даты регистрации в демо больше
нет, даже без `-demo-quiet`. Флаг отключает предложение набора эмодзи.

См. [исследование кошелька и маршрутизацию запросов](GRAM_WALLET.md).
