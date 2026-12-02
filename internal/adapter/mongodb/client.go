// Package mongodb is the MongoDB adapter (official driver v2).
package mongodb

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/mongo/readpref"
)

const serverSelectionTimeout = 5 * time.Second

// Client wraps the driver client and the database used by the application.
type Client struct {
	client *mongo.Client
	db     *mongo.Database
}

// Connect creates the client and verifies the server is reachable with a ping.
// The driver connects lazily, so without the ping a wrong URI would only
// show up on the first query.
func Connect(ctx context.Context, uri, dbName string) (*Client, error) {
	opts := options.Client().
		ApplyURI(uri).
		SetServerSelectionTimeout(serverSelectionTimeout)

	c, err := mongo.Connect(opts)
	if err != nil {
		return nil, fmt.Errorf("mongodb connect: %w", err)
	}

	cl := &Client{client: c, db: c.Database(dbName)}
	if err := cl.Ping(ctx); err != nil {
		_ = c.Disconnect(context.Background())
		return nil, err
	}
	return cl, nil
}

// Ping checks that the primary is reachable.
func (c *Client) Ping(ctx context.Context) error {
	if err := c.client.Ping(ctx, readpref.Primary()); err != nil {
		return fmt.Errorf("mongodb ping: %w", err)
	}
	return nil
}

// Database returns the application database (used by repositories later).
func (c *Client) Database() *mongo.Database { return c.db }

// Close disconnects from MongoDB, waiting for in-flight operations until ctx ends.
func (c *Client) Close(ctx context.Context) error {
	return c.client.Disconnect(ctx)
}
