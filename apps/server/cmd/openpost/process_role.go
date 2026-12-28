package main

import (
	"fmt"
	"strings"
)

type processRole string

const (
	processRoleAll     processRole = "all"
	processRoleWeb     processRole = "web"
	processRoleWorker  processRole = "worker"
	processRoleMigrate processRole = "migrate"
	// Maintenance is an internal database-only role selected by bounded admin
	// commands. It never starts HTTP or durable workers.
	processRoleMaintenance processRole = "maintenance"
)

const processUsage = "usage: openpost [all|web|worker|migrate|check-config|grant-admin --email <address>|create-account --email <address> --password-file <path> [--plan founder|team|agency] [--workspace <name>] [--timezone <tz>] [--name <display name>]|delete-account --email <address> [--yes]|gift-plan --email <address> [--plan founder|team|agency] [--remove]|gift-plan --list|refund-payment --payment <id> [--reason <text>] [--yes]|rotate-encryption-key|db import-sqlite --from <file> --to <url> [--dry-run]]"

type processCommand struct {
	role                processRole
	checkConfig         bool
	rotateEncryptionKey bool
	grantAdminEmail     string
	createAccount       *createAccountCommand
	deleteAccount       *deleteAccountCommand
	giftPlan            *giftPlanCommand
	refundPayment       *refundPaymentCommand
	showHelp            bool
	importSQLite        *importSQLiteCommand
}

// accountCommands are the short commands about one account or payment.
var accountCommands = map[string]func(*processCommand, []string) error{
	"grant-admin": func(command *processCommand, args []string) error {
		if len(args) != 2 || args[0] != "--email" || strings.TrimSpace(args[1]) == "" {
			return fmt.Errorf("grant-admin requires --email <address>")
		}
		command.grantAdminEmail = strings.TrimSpace(args[1])
		return nil
	},
	"create-account": func(command *processCommand, args []string) (err error) {
		command.createAccount, err = parseCreateAccountCommand(args)
		return err
	},
	"delete-account": func(command *processCommand, args []string) (err error) {
		command.deleteAccount, err = parseDeleteAccountCommand(args)
		return err
	},
	"gift-plan": func(command *processCommand, args []string) (err error) {
		command.giftPlan, err = parseGiftPlanCommand(args)
		return err
	},
	"refund-payment": func(command *processCommand, args []string) (err error) {
		command.refundPayment, err = parseRefundPaymentCommand(args)
		return err
	},
}

func parseProcessCommand(args []string) (processCommand, error) {
	if len(args) == 0 {
		return processCommand{role: processRoleAll}, nil
	}
	if parse, known := accountCommands[args[0]]; known {
		command := processCommand{role: processRoleMaintenance}
		if err := parse(&command, args[1:]); err != nil {
			return processCommand{}, fmt.Errorf("%w\n%s", err, processUsage)
		}
		return command, nil
	}
	if args[0] == "db" {
		command, err := parseImportSQLiteCommand(args[1:])
		if err != nil {
			return processCommand{}, fmt.Errorf("%w\n%s", err, processUsage)
		}
		return processCommand{importSQLite: command}, nil
	}
	if len(args) != 1 {
		return processCommand{}, fmt.Errorf("%s", processUsage)
	}
	return parseSingleWordCommand(args[0])
}

// parseSingleWordCommand parses the commands that take no arguments.
func parseSingleWordCommand(command string) (processCommand, error) {
	switch command {
	case string(processRoleAll):
		return processCommand{role: processRoleAll}, nil
	case string(processRoleWeb):
		return processCommand{role: processRoleWeb}, nil
	case string(processRoleWorker):
		return processCommand{role: processRoleWorker}, nil
	case string(processRoleMigrate):
		return processCommand{role: processRoleMigrate}, nil
	case "check-config":
		return processCommand{checkConfig: true}, nil
	case "rotate-encryption-key":
		return processCommand{role: processRoleMaintenance, rotateEncryptionKey: true}, nil
	case "help", "-h", "--help":
		return processCommand{showHelp: true}, nil
	default:
		return processCommand{}, fmt.Errorf("unknown command %q\n%s", command, processUsage)
	}
}

func (r processRole) runsWeb() bool {
	return r == processRoleAll || r == processRoleWeb
}

func (r processRole) runsWorker() bool {
	return r == processRoleAll || r == processRoleWorker
}

func (r processRole) autoMigrates() bool {
	return r == processRoleAll || r == processRoleMigrate
}

// attachesToRunningServer reports whether the command may share the bundled
// PostgreSQL of an OpenPost process already running on the same data, as
// `docker compose exec` does. Only short account commands qualify; commands
// such as rotate-encryption-key still need the instance stopped.
func (c processCommand) attachesToRunningServer() bool {
	return c.grantAdminEmail != "" || c.createAccount != nil || c.deleteAccount != nil ||
		c.giftPlan != nil || c.refundPayment != nil
}
