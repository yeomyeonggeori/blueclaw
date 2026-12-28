package sealing

import (
	"context"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"fmt"
)

var errPreparedStatement = errors.New("a sealed database runs queries directly, because a prepared statement would answer without opening what it reads")

func (key Key) Around(connector driver.Connector) driver.Connector {
	if !key.IsPresent() {
		return connector
	}
	return sealingConnector{Connector: connector, key: key}
}

type sealingConnector struct {
	driver.Connector
	key Key
}

func (connector sealingConnector) Connect(ctx context.Context) (driver.Conn, error) {
	opened, errorValue := connector.Connector.Connect(ctx)
	if errorValue != nil {
		return nil, errorValue
	}
	connection, isUsable := opened.(directConnection)
	if !isUsable {
		return nil, errors.Join(fmt.Errorf("%T cannot carry sealed content", opened), opened.Close())
	}
	return sealingConnection{directConnection: connection, key: connector.key}, nil
}

type directConnection interface {
	driver.Conn
	driver.ConnBeginTx
	driver.ExecerContext
	driver.QueryerContext
	driver.Pinger
	driver.SessionResetter
}

type sealingConnection struct {
	directConnection
	key Key
}

func (connection sealingConnection) Prepare(string) (driver.Stmt, error) {
	return nil, errPreparedStatement
}

func (connection sealingConnection) CheckNamedValue(argument *driver.NamedValue) error {
	stored, errorValue := connection.key.stored(argument.Value)
	argument.Value = stored
	return errorValue
}

func (key Key) stored(value any) (any, error) {
	switch content := value.(type) {
	case Text:
		return string(key.seal([]byte(content))), nil
	case []Text:
		return eachStored(content, func(text Text) string { return string(key.seal([]byte(text))) }), nil
	case Bytes:
		return key.seal(content), nil
	case Document:
		return key.sealDocument(content)
	case Digest:
		return key.digestOf(content[:]), nil
	case []PartHash:
		return eachStored(content, func(hash PartHash) string { return hex.EncodeToString(key.digestOf([]byte(hash))) }), nil
	}
	return value, nil
}

func eachStored[Value any](values []Value, store func(Value) string) []string {
	stored := make([]string, len(values))
	for index, value := range values {
		stored[index] = store(value)
	}
	return stored
}

func (connection sealingConnection) QueryContext(ctx context.Context, query string, arguments []driver.NamedValue) (driver.Rows, error) {
	rows, errorValue := connection.directConnection.QueryContext(ctx, query, arguments)
	if errorValue != nil {
		return nil, errorValue
	}
	return openingRows{Rows: rows, key: connection.key}, nil
}

type openingRows struct {
	driver.Rows
	key Key
}

func (rows openingRows) Next(values []driver.Value) error {
	if errorValue := rows.Rows.Next(values); errorValue != nil {
		return errorValue
	}
	for index, value := range values {
		opened, errorValue := rows.key.opened(value)
		if errorValue != nil {
			return errorValue
		}
		values[index] = opened
	}
	return nil
}

func (key Key) opened(value driver.Value) (driver.Value, error) {
	switch stored := value.(type) {
	case string:
		content, errorValue := key.open([]byte(stored))
		return string(content), errorValue
	case []byte:
		return key.open(stored)
	}
	return value, nil
}
