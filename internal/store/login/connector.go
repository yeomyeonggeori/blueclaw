package login

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
)

const setting = "agent_store.login"

func (source Source) Around(connector driver.Connector) driver.Connector {
	if source == nil {
		return connector
	}
	return namingConnector{Connector: connector, source: source}
}

type namingConnector struct {
	driver.Connector
	source Source
}

func (connector namingConnector) Connect(ctx context.Context) (driver.Conn, error) {
	opened, errorValue := connector.Connector.Connect(ctx)
	if errorValue != nil {
		return nil, errorValue
	}
	connection, isPostgres := opened.(*stdlib.Conn)
	if !isPostgres {
		return nil, errors.Join(fmt.Errorf("%T cannot name a login", opened), opened.Close())
	}
	return &namingConnection{Conn: connection, source: connector.source}, nil
}

type namingConnection struct {
	*stdlib.Conn
	source          Source
	isInTransaction bool
}

func (connection *namingConnection) begin(ctx context.Context) (pgx.Tx, error) {
	token, errorValue := connection.source.present()
	if errorValue != nil {
		return nil, errorValue
	}
	transaction, errorValue := connection.Conn.Conn().BeginTx(ctx, pgx.TxOptions{
		BeginQuery: "begin; set local " + setting + " = '" + token + "'",
	})
	if errorValue != nil && pgconn.SafeToRetry(errorValue) {
		return nil, driver.ErrBadConn
	}
	return transaction, errorValue
}

func (connection *namingConnection) BeginTx(ctx context.Context, options driver.TxOptions) (driver.Tx, error) {
	if options != (driver.TxOptions{}) {
		return nil, errors.New("a transaction that names its login takes no other options")
	}
	transaction, errorValue := connection.begin(ctx)
	if errorValue != nil {
		return nil, errorValue
	}
	connection.isInTransaction = true
	return namedTransaction{transaction: transaction, connection: connection, ctx: ctx}, nil
}

type namedTransaction struct {
	transaction pgx.Tx
	connection  *namingConnection
	ctx         context.Context
}

func (named namedTransaction) Commit() error {
	named.connection.isInTransaction = false
	return named.transaction.Commit(named.ctx)
}

func (named namedTransaction) Rollback() error {
	named.connection.isInTransaction = false
	return named.transaction.Rollback(named.ctx)
}

func (connection *namingConnection) ExecContext(ctx context.Context, query string, arguments []driver.NamedValue) (driver.Result, error) {
	if connection.isInTransaction {
		return connection.Conn.ExecContext(ctx, query, arguments)
	}
	transaction, errorValue := connection.begin(ctx)
	if errorValue != nil {
		return nil, errorValue
	}
	result, errorValue := connection.Conn.ExecContext(ctx, query, arguments)
	if errorValue != nil {
		return nil, errors.Join(errorValue, transaction.Rollback(ctx))
	}
	return result, transaction.Commit(ctx)
}

func (connection *namingConnection) QueryContext(ctx context.Context, query string, arguments []driver.NamedValue) (driver.Rows, error) {
	if connection.isInTransaction {
		return connection.Conn.QueryContext(ctx, query, arguments)
	}
	transaction, errorValue := connection.begin(ctx)
	if errorValue != nil {
		return nil, errorValue
	}
	rows, errorValue := connection.Conn.QueryContext(ctx, query, arguments)
	if errorValue != nil {
		return nil, errors.Join(errorValue, transaction.Rollback(ctx))
	}
	return &namedRows{Rows: rows, settle: func(hasFailed bool) error {
		if hasFailed {
			return transaction.Rollback(ctx)
		}
		return transaction.Commit(ctx)
	}}, nil
}

type namedRows struct {
	driver.Rows
	settle    func(hasFailed bool) error
	isSettled bool
}

func (rows *namedRows) Next(values []driver.Value) error {
	errorValue := rows.Rows.Next(values)
	if errorValue == nil {
		return nil
	}
	if errorValue != io.EOF {
		return errors.Join(errorValue, rows.settleOnce(true))
	}
	if errorValue := rows.settleOnce(false); errorValue != nil {
		return errorValue
	}
	return io.EOF
}

func (rows *namedRows) Close() error {
	errorValue := rows.Rows.Close()
	return errors.Join(errorValue, rows.settleOnce(errorValue != nil))
}

func (rows *namedRows) settleOnce(hasFailed bool) error {
	if rows.isSettled {
		return nil
	}
	rows.isSettled = true
	return rows.settle(hasFailed)
}
