# Локальный адаптер BotVane

Приложение запускает собственный тестовый HTTP-сервер. Передайте его адрес в `-fixture-url` команды `run`, `suite` или `gui`. Поддерживается HTTP с числовым loopback IP. BotVane передаёт JSON методом POST с заголовком `X-BotVane-Fixture: scenario`. Ожидается HTTP 200 и JSON, при ошибке верните HTTP 4xx или 5xx с полем `error`.

| Путь | Поля запроса | Назначение |
|---|---|---|
| /fixture/start | id, batch, name, file, chat_id, fixtures | Перед первым шагом проверить и применить состояние. Без fixtures приходит null. Для одиночного запуска batch пуст. Верните `{}` или `{"wait_updates":true}` |
| /fixture/event | id, event, params | Изменить данные активного сценария. Проверяйте id и параметры до записи. Верните `{"ok":true}` после применения |
| /fixture/update | id, chat_id, type, поля события | При telegram_updates доставить событие в тестовый бот и подтвердить завершение обработки |
| /fixture/wait | id, type, key | При wait_updates дождаться завершения события. Для message ключом служит строка с message_id, для callback_query и inline_query — ID запроса, для chosen_inline_result — result_id |
| /fixture/finish | id, status | Закрыть измерение одного сценария. Статус passed, failed, error или stopped |
| /fixture/complete | batch | Завершить общий замер после набора |
| /fixture/coverage | id | Пустое значение запрашивает индекс прогонов, ID прогона запрашивает отчёт |

Для адаптера без покрытия достаточно вернуть `{}` на finish и complete, а для coverage — `{"active":false,"runs":[]}`. Сброс чата через GUI вызывает POST /fixture/reset с заголовком `X-BotVane-Fixture: reset` и строковым chat_id.

Чтобы принимать дополнительные [события Telegram](scenarios.md), верните `{"telegram_updates":true}` из `/fixture/start`. Для `type: send_message` в запросе на `/fixture/update` передаются `text` и `entities`, для `type: my_chat_member` передаётся `status` со значением `kicked` или `member`. Сверьте ID активного сценария и личного чата. Дождитесь обработки события и верните `{"ok":true}`. BotVane запоминает позицию в outbox до отправки запроса. Для этих шагов дополнительного вызова `/fixture/wait` не будет. Обычные сообщения без разметки и `replay_callback` отправляются через tgfake.

Для отчёта о покрытии индекс содержит active и runs в порядке убывания времени. Поля прогона — id, time (ISO 8601), title, suite (boolean), count, revision, state (processing, ready или error). Отчёт содержит cases (name, file, status) и files. Каждый файл содержит path, lines и branches в формате [выполнено, всего], missing (номера строк), edges (пары номеров строк) и functions. Для функции задаются name, line, handler (boolean) и tests (индексы в cases с нуля).

Для сценария с несколькими пользователями адаптер может вернуть из `/fixture/event` поле `chat_id` с положительным целым ID нового личного чата. BotVane начинает новое окно наблюдения и очищает ссылки на вызовы предыдущего чата. Адаптер сам подготавливает профиль и связывает его с тем же ID прогона. Без поля `chat_id` собранные ссылки сохраняются.

Если событие стенда может отправить боту сообщение или повторить нажатие, верните `{"event_updates":true}` из `/fixture/start`. Этот флаг совместим с `wait_updates`. Перед событием BotVane запоминает позицию в outbox. Адаптер дожидается обработки обновления и возвращает из `/fixture/event` его `{"callback_query_id":"cbq-42"}` или `{"message_id":123}`. Тогда следующий `wait_call` видит ответы начиная с запомненной позиции. Для `answerCallbackQuery` проверяется ID нового нажатия. События без этих полей сохраняют прежнее окно ожидания.
