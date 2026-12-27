package admincmd

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/dujiao-next/internal/config"
	notificationsmtp "github.com/dujiao-next/internal/modules/notification/infrastructure/smtp"
	settingsapp "github.com/dujiao-next/internal/modules/settings/application"
	settingsstore "github.com/dujiao-next/internal/modules/settings/infrastructure/gormstore"
	settingsmessaging "github.com/dujiao-next/internal/modules/settings/schema/messaging"
	"gorm.io/gorm"
)

type alertEmailSender func(cfg config.EmailConfig, toEmail, subject, body string) error

func defaultAlertEmailSender(cfg config.EmailConfig, toEmail, subject, body string) error {
	return notificationsmtp.New(&cfg).SendCustomEmail(toEmail, subject, body)
}

// RunSendAlert 发送运维告警邮件，复用后台 settings 中的 SMTP 配置并在不可用时回退 config.yml。
func RunSendAlert(args []string, defaultCfg config.EmailConfig, db *gorm.DB) {
	if err := sendAlert(args, defaultCfg, db, os.Stdin, os.Stdout, defaultAlertEmailSender); err != nil {
		fmt.Fprintf(os.Stderr, "send-alert: %v\n", err)
		os.Exit(1)
	}
}

func sendAlert(args []string, defaultCfg config.EmailConfig, db *gorm.DB, stdin io.Reader, stdout io.Writer, send alertEmailSender) error {
	fs := flag.NewFlagSet("send-alert", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	to := fs.String("to", "", "alert recipient email")
	subject := fs.String("subject", "", "alert email subject")
	body := fs.String("body", "", "alert email body (use '-' to read from stdin)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	toEmail := strings.TrimSpace(*to)
	if toEmail == "" {
		return fmt.Errorf("missing --to")
	}

	alertBody := *body
	if alertBody == "-" {
		raw, err := io.ReadAll(io.LimitReader(stdin, 64*1024))
		if err != nil {
			return fmt.Errorf("read stdin body: %w", err)
		}
		alertBody = string(raw)
	}
	alertSubject := strings.TrimSpace(*subject)
	if alertSubject == "" {
		alertSubject = "[Dujiao-Next Alert] 服务监控告警"
	}

	emailCfg, err := resolveAlertEmailConfig(defaultCfg, db)
	if err != nil {
		// 数据库异常本身往往正是触发告警的原因，尽量回退静态配置继续发送。
		fmt.Fprintf(os.Stderr, "send-alert: warn: load smtp_config from db failed, falling back to config.yml: %v\n", err)
	}
	if !emailCfg.Enabled {
		return fmt.Errorf("email service is disabled in smtp settings and config.yml")
	}

	if err := send(emailCfg, toEmail, alertSubject, alertBody); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "alert email sent to %s\n", toEmail)
	return nil
}

func resolveAlertEmailConfig(defaultCfg config.EmailConfig, db *gorm.DB) (config.EmailConfig, error) {
	if db == nil {
		return settingsmessaging.SMTPSettingToConfig(settingsmessaging.DefaultSMTPSetting(defaultCfg)), nil
	}
	svc := settingsapp.NewService(settingsstore.New(db))
	setting, err := svc.GetSMTPSetting(defaultCfg)
	if err != nil {
		return settingsmessaging.SMTPSettingToConfig(settingsmessaging.DefaultSMTPSetting(defaultCfg)), err
	}
	return settingsmessaging.SMTPSettingToConfig(setting), nil
}
