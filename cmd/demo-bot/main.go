// Command demo-bot is a polling fixture for the local BotVane demo.
package main

import (
	"context"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
)

const (
	fakeToken   = "123456:BOTVANE_DEMO"
	defaultURL  = "http://127.0.0.1:18790"
	confirmMenu = "menu:confirm"
)

func main() {
	baseURL := os.Getenv("TGFAKE_URL")
	if baseURL == "" {
		baseURL = defaultURL
	}
	origin, err := url.Parse(baseURL)
	if err != nil || origin.Scheme != "http" || origin.Hostname() == "" || origin.User != nil ||
		(origin.Path != "" && origin.Path != "/") || origin.RawQuery != "" || origin.ForceQuery || origin.Fragment != "" {
		log.Fatal("TGFAKE_URL must be an HTTP origin such as " + defaultURL)
	}

	bot, err := gotgbot.NewBot(fakeToken, &gotgbot.BotOpts{
		DisableTokenCheck: true,
		BotClient: &gotgbot.BaseBotClient{
			Client: http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			}},
			DefaultRequestOpts: &gotgbot.RequestOpts{
				APIURL:  baseURL,
				Timeout: 15 * time.Second,
			},
		},
	})
	if err != nil {
		log.Fatal(err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	poll(ctx, bot)
}

func poll(ctx context.Context, bot *gotgbot.Bot) {
	opts := gotgbot.GetUpdatesOpts{
		Timeout:        10,
		AllowedUpdates: []string{"message", "callback_query"},
	}
	for ctx.Err() == nil {
		updates, err := bot.GetUpdatesWithContext(ctx, &opts)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Printf("getUpdates: %v", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
				continue
			}
		}
		for _, update := range updates {
			if err := handleUpdate(ctx, bot, update); err != nil {
				log.Printf("update %d: %v", update.UpdateId, err)
			}
			opts.Offset = update.UpdateId + 1
		}
	}
}

func handleUpdate(ctx context.Context, bot *gotgbot.Bot, update gotgbot.Update) error {
	if message := update.Message; message != nil && strings.HasPrefix(message.Text, "/echo ") {
		_, err := bot.SendMessageWithContext(ctx, message.Chat.Id, "Эхо: "+strings.TrimPrefix(message.Text, "/echo "), nil)
		return err
	}
	if message := update.Message; message != nil && message.Text == "/coffee" {
		return coffeeMenu(ctx, bot, message.Chat.Id)
	}
	if query := update.CallbackQuery; query != nil && query.Message != nil && strings.HasPrefix(query.Data, "coffee:") {
		return coffeeSelection(ctx, bot, query)
	}
	if message := update.Message; message != nil && message.Text == "/start" {
		if _, err := bot.SendChatActionWithContext(ctx, message.Chat.Id, "typing", nil); err != nil {
			return err
		}
		_, err := bot.SendMessageWithContext(ctx, message.Chat.Id, "Choose an option", &gotgbot.SendMessageOpts{
			ReplyMarkup: gotgbot.InlineKeyboardMarkup{
				InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
					{{Text: "Confirm", CallbackData: confirmMenu}},
				},
			},
		})
		return err
	}

	if query := update.CallbackQuery; query != nil && query.Data == confirmMenu && query.Message != nil {
		if _, err := bot.AnswerCallbackQueryWithContext(ctx, query.Id, &gotgbot.AnswerCallbackQueryOpts{
			Text: "Confirmed",
		}); err != nil {
			return err
		}
		_, _, err := bot.EditMessageTextWithContext(ctx, &gotgbot.EditMessageTextOpts{
			ChatId:    query.Message.GetChat().Id,
			MessageId: query.Message.GetMessageId(),
			Text:      "Selection confirmed",
		})
		return err
	}
	return nil
}
