package main

import (
	"context"

	"github.com/PaulSonOfLars/gotgbot/v2"
)

const coffeeWelcome = "☕ <b>Маяк · Кофейня</b>\n\nВыберите напиток. Готовим на вынос за 5 минут."

func drinks() gotgbot.InlineKeyboardMarkup {
	return gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
		{{Text: "☕ Капучино", CallbackData: "coffee:cappuccino"}, {Text: "🥛 Латте", CallbackData: "coffee:latte"}},
		{{Text: "Отменить заказ", CallbackData: "coffee:cancel"}},
	}}
}

func coffeeMenu(ctx context.Context, bot *gotgbot.Bot, chat int64) error {
	_, err := bot.SendMessageWithContext(ctx, chat, coffeeWelcome, &gotgbot.SendMessageOpts{ParseMode: "HTML", ReplyMarkup: drinks()})
	return err
}

// Each callback identifies the complete selection. Two chats can use the
// demo at once without sharing a cart or needing a database.
func coffeeSelection(ctx context.Context, bot *gotgbot.Bot, q *gotgbot.CallbackQuery) error {
	edit := &gotgbot.EditMessageTextOpts{ChatId: q.Message.GetChat().Id, MessageId: q.Message.GetMessageId(), ParseMode: "HTML"}
	ack := "Меню"
	switch q.Data {
	case "coffee:back":
		edit.Text, edit.ReplyMarkup = coffeeWelcome, drinks()
	case "coffee:latte", "coffee:cappuccino":
		drink := "Капучино"
		if q.Data == "coffee:latte" {
			drink = "Латте"
		}
		ack = drink
		edit.Text = "☕ <b>Ваш заказ</b>\n\n" + drink + " · 300 мл\nГотовность через <b>5 минут</b>.\n\n<i>Подтвердите заказ или выберите другой напиток.</i>"
		edit.ReplyMarkup = gotgbot.InlineKeyboardMarkup{InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
			{{Text: "✅ Подтвердить", CallbackData: q.Data + ":confirm"}},
			{{Text: "← К напиткам", CallbackData: "coffee:back"}, {Text: "Отменить заказ", CallbackData: "coffee:cancel"}},
		}}
	case "coffee:latte:confirm", "coffee:cappuccino:confirm":
		drink := "Капучино"
		if q.Data == "coffee:latte:confirm" {
			drink = "Латте"
		}
		ack = "Заказ принят"
		edit.Text = "✅ <b>Заказ принят</b>\n\n" + drink + " · 300 мл\nЗаберите на стойке через 5 минут."
	case "coffee:cancel":
		ack = "Заказ отменён"
		edit.Text = "Заказ отменён. Чтобы начать заново, отправьте /coffee."
	default:
		_, err := bot.AnswerCallbackQueryWithContext(ctx, q.Id, &gotgbot.AnswerCallbackQueryOpts{Text: "Откройте /coffee заново"})
		return err
	}
	if _, err := bot.AnswerCallbackQueryWithContext(ctx, q.Id, &gotgbot.AnswerCallbackQueryOpts{Text: ack}); err != nil {
		return err
	}
	_, _, err := bot.EditMessageTextWithContext(ctx, edit)
	return err
}
