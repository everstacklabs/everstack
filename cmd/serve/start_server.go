package serve

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
	"github.com/gorilla/mux"
)
