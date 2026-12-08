package repository

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/vyerru/lapor-kampus/app/model"
)

const csatCollectionName = "csat_reviews"

// CSATRepository menyimpan satu CSAT review per ticket di MongoDB.
// `ErrDuplicate` dipetakan dari unique violation; `ErrNotFound` dipakai bila
// implementasi read-only membutuhkan lookup.
type CSATRepository interface {
	EnsureIndexes(ctx context.Context) error
	Create(ctx context.Context, review model.CSATReview) (model.CSATReview, error)
	FindByTicketID(ctx context.Context, ticketID int) (model.CSATReview, error)
	// Stats mengagregasi review dengan created_at pada rentang [from, to).
	Stats(ctx context.Context, from, to time.Time) (model.CSATStats, error)
}

type csatDocument struct {
	ID        bson.ObjectID `bson:"_id,omitempty"`
	TicketID  int           `bson:"ticket_id"`
	Score     int           `bson:"score"`
	Comment   string        `bson:"comment,omitempty"`
	CreatedAt time.Time     `bson:"created_at"`
}

type mongoCSATRepository struct {
	col *mongo.Collection
}

// NewCSATRepository membuat implementasi MongoDB untuk CSATRepository.
func NewCSATRepository(db *mongo.Database) *mongoCSATRepository {
	return &mongoCSATRepository{
		col: db.Collection(csatCollectionName),
	}
}

func (r *mongoCSATRepository) EnsureIndexes(ctx context.Context) error {
	idx := mongo.IndexModel{
		Keys: bson.D{{Key: "ticket_id", Value: 1}},
		Options: options.Index().
			SetUnique(true).
			SetName("uniq_csat_ticket_id"),
	}
	if _, err := r.col.Indexes().CreateOne(ctx, idx); err != nil {
		return fmt.Errorf("ensure csat indexes: %w", err)
	}
	return nil
}

func (r *mongoCSATRepository) Create(ctx context.Context, review model.CSATReview) (model.CSATReview, error) {
	createdAt := review.CreatedAt.UTC()
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}

	doc := csatDocument{
		ID:        bson.NewObjectID(),
		TicketID:  review.TicketID,
		Score:     review.Score,
		Comment:   review.Comment,
		CreatedAt: createdAt,
	}

	if _, err := r.col.InsertOne(ctx, doc); err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return model.CSATReview{}, ErrDuplicate
		}
		return model.CSATReview{}, fmt.Errorf("create csat review: %w", err)
	}

	return doc.toModel(), nil
}

func (r *mongoCSATRepository) FindByTicketID(ctx context.Context, ticketID int) (model.CSATReview, error) {
	var doc csatDocument
	err := r.col.FindOne(ctx, bson.D{{Key: "ticket_id", Value: ticketID}}).Decode(&doc)
	if err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return model.CSATReview{}, ErrNotFound
		}
		return model.CSATReview{}, fmt.Errorf("find csat review by ticket_id: %w", err)
	}
	return doc.toModel(), nil
}

func (r *mongoCSATRepository) Stats(ctx context.Context, from, to time.Time) (model.CSATStats, error) {
	pipeline := mongo.Pipeline{
		{{Key: "$match", Value: bson.D{
			{Key: "created_at", Value: bson.D{
				{Key: "$gte", Value: from.UTC()},
				{Key: "$lt", Value: to.UTC()},
			}},
		}}},
		{{Key: "$group", Value: bson.D{
			{Key: "_id", Value: nil},
			{Key: "reviews", Value: bson.D{{Key: "$sum", Value: 1}}},
			{Key: "average", Value: bson.D{{Key: "$avg", Value: "$score"}}},
		}}},
	}

	cursor, err := r.col.Aggregate(ctx, pipeline)
	if err != nil {
		return model.CSATStats{}, fmt.Errorf("aggregate csat stats: %w", err)
	}
	defer func() { _ = cursor.Close(ctx) }()

	if !cursor.Next(ctx) {
		if err := cursor.Err(); err != nil {
			return model.CSATStats{}, fmt.Errorf("iterate csat stats: %w", err)
		}
		return model.CSATStats{Reviews: 0, Average: 0}, nil
	}

	var agg struct {
		Reviews int     `bson:"reviews"`
		Average float64 `bson:"average"`
	}
	if err := cursor.Decode(&agg); err != nil {
		return model.CSATStats{}, fmt.Errorf("decode csat stats: %w", err)
	}
	if err := cursor.Err(); err != nil {
		return model.CSATStats{}, fmt.Errorf("cursor csat stats: %w", err)
	}

	return model.CSATStats{
		Reviews: agg.Reviews,
		Average: math.Round(agg.Average*100) / 100,
	}, nil
}

func (d csatDocument) toModel() model.CSATReview {
	return model.CSATReview{
		ID:        d.ID.Hex(),
		TicketID:  d.TicketID,
		Score:     d.Score,
		Comment:   d.Comment,
		CreatedAt: d.CreatedAt.UTC(),
	}
}
