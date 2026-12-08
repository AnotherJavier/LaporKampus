package repository

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/vyerru/lapor-kampus/app/model"
)

// MessageRepository menyimpan dan membaca utas pesan tiket di MongoDB.
type MessageRepository interface {
	EnsureIndexes(ctx context.Context) error
	Create(ctx context.Context, message model.TicketMessage) (model.TicketMessage, error)
	List(ctx context.Context, query model.TicketMessageQuery) ([]model.TicketMessage, bool, error)
}

type messageRepository struct {
	messages *mongo.Collection
}

// NewMessageRepository memakai database MongoDB yang sudah dirakit main.
func NewMessageRepository(db *mongo.Database) *messageRepository {
	return &messageRepository{messages: db.Collection("ticket_messages")}
}

type attachmentDocument struct {
	Filename string `bson:"filename"`
	URL      string `bson:"url"`
	MIMEType string `bson:"mime_type,omitempty"`
	Size     int64  `bson:"size,omitempty"`
}

type messageDocument struct {
	ID          bson.ObjectID        `bson:"_id,omitempty"`
	TicketID    int                  `bson:"ticket_id"`
	AuthorID    int                  `bson:"author_id"`
	Body        string               `bson:"body"`
	Attachments []attachmentDocument `bson:"attachments"`
	CreatedAt   time.Time            `bson:"created_at"`
}

// EnsureIndexes membuat satu index yang melayani filter tiket sekaligus
// urutan kronologis. _id ikut di belakang sebagai tie-breaker keyset.
func (r *messageRepository) EnsureIndexes(ctx context.Context) error {
	_, err := r.messages.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys: bson.D{
			{Key: "ticket_id", Value: 1},
			{Key: "created_at", Value: 1},
			{Key: "_id", Value: 1},
		},
		Options: options.Index().SetName("ticket_messages_ticket_created_idx"),
	})
	if err != nil {
		return fmt.Errorf("membuat index ticket_messages: %w", err)
	}
	return nil
}

func (r *messageRepository) Create(ctx context.Context, message model.TicketMessage) (model.TicketMessage, error) {
	if message.ID == "" {
		message.ID = bson.NewObjectID().Hex()
	}
	objectID, err := bson.ObjectIDFromHex(message.ID)
	if err != nil {
		return model.TicketMessage{}, fmt.Errorf("object id pesan tidak valid: %w", err)
	}
	if message.CreatedAt.IsZero() {
		message.CreatedAt = time.Now().UTC()
	}

	document := toMessageDocument(message)
	document.ID = objectID
	if _, err := r.messages.InsertOne(ctx, document); err != nil {
		return model.TicketMessage{}, fmt.Errorf("menyimpan pesan tiket: %w", err)
	}
	return message, nil
}

func (r *messageRepository) List(
	ctx context.Context,
	query model.TicketMessageQuery,
) ([]model.TicketMessage, bool, error) {
	limit := query.Limit
	if limit < 1 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}

	filter := bson.D{{Key: "ticket_id", Value: query.TicketID}}
	if query.After != nil {
		afterID, err := bson.ObjectIDFromHex(query.After.ID)
		if err != nil {
			return nil, false, fmt.Errorf("cursor pesan tidak valid: %w", err)
		}
		filter = append(filter, bson.E{Key: "$or", Value: bson.A{
			bson.D{{Key: "created_at", Value: bson.D{{Key: "$gt", Value: query.After.CreatedAt.UTC()}}}},
			bson.D{
				{Key: "created_at", Value: query.After.CreatedAt.UTC()},
				{Key: "_id", Value: bson.D{{Key: "$gt", Value: afterID}}},
			},
		}})
	}

	cursor, err := r.messages.Find(ctx, filter, options.Find().
		SetSort(bson.D{
			{Key: "created_at", Value: 1},
			{Key: "_id", Value: 1},
		}).
		SetLimit(int64(limit+1)))
	if err != nil {
		return nil, false, fmt.Errorf("membaca pesan tiket: %w", err)
	}
	defer func() { _ = cursor.Close(ctx) }()

	messages := make([]model.TicketMessage, 0, limit+1)
	for cursor.Next(ctx) {
		var document messageDocument
		if err := cursor.Decode(&document); err != nil {
			return nil, false, fmt.Errorf("decode pesan tiket: %w", err)
		}
		messages = append(messages, fromMessageDocument(document))
	}
	if err := cursor.Err(); err != nil {
		return nil, false, fmt.Errorf("iterasi pesan tiket: %w", err)
	}

	hasMore := len(messages) > limit
	if hasMore {
		messages = messages[:limit]
	}
	return messages, hasMore, nil
}

func toMessageDocument(message model.TicketMessage) messageDocument {
	attachments := make([]attachmentDocument, 0, len(message.Attachments))
	for _, attachment := range message.Attachments {
		attachments = append(attachments, attachmentDocument{
			Filename: attachment.Filename,
			URL:      attachment.URL,
			MIMEType: attachment.MIMEType,
			Size:     attachment.Size,
		})
	}
	return messageDocument{
		TicketID:    message.TicketID,
		AuthorID:    message.AuthorID,
		Body:        message.Body,
		Attachments: attachments,
		CreatedAt:   message.CreatedAt.UTC(),
	}
}

func fromMessageDocument(document messageDocument) model.TicketMessage {
	attachments := make([]model.Attachment, 0, len(document.Attachments))
	for _, attachment := range document.Attachments {
		attachments = append(attachments, model.Attachment{
			Filename: attachment.Filename,
			URL:      attachment.URL,
			MIMEType: attachment.MIMEType,
			Size:     attachment.Size,
		})
	}
	return model.TicketMessage{
		ID:          document.ID.Hex(),
		TicketID:    document.TicketID,
		AuthorID:    document.AuthorID,
		Body:        document.Body,
		Attachments: attachments,
		CreatedAt:   document.CreatedAt.UTC(),
	}
}
