package store

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// mongoUser and mongoNote are the document shapes. They are distinct from the
// exported User and Note so storage field names stay explicit and lowercase.
type mongoUser struct {
	ID           string    `bson:"id"`
	Email        string    `bson:"email"`
	Name         string    `bson:"name"`
	PasswordHash string    `bson:"password_hash"`
	CreatedAt    time.Time `bson:"created_at"`
}

type mongoNote struct {
	ID        string    `bson:"id"`
	UserID    string    `bson:"user_id"`
	Title     string    `bson:"title"`
	Content   string    `bson:"content"`
	CreatedAt time.Time `bson:"created_at"`
	UpdatedAt time.Time `bson:"updated_at"`
}

// Mongo is a MongoDB-backed DataStore.
type Mongo struct {
	client *mongo.Client
	users  *mongo.Collection
	notes  *mongo.Collection
}

// NewMongo connects to MongoDB at uri, verifies the connection, creates the
// indexes, and returns the store. The returned close function disconnects the
// client.
func NewMongo(ctx context.Context, uri, database string) (*Mongo, error) {
	client, err := mongo.Connect(options.Client().ApplyURI(uri))
	if err != nil {
		return nil, fmt.Errorf("connect to MongoDB: %w", err)
	}

	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := client.Ping(pingCtx, nil); err != nil {
		_ = client.Disconnect(context.WithoutCancel(ctx))
		return nil, fmt.Errorf("ping MongoDB: %w", err)
	}

	db := client.Database(database)
	s := &Mongo{
		client: client,
		users:  db.Collection("users"),
		notes:  db.Collection("notes"),
	}
	if err := s.createIndexes(pingCtx); err != nil {
		_ = client.Disconnect(context.WithoutCancel(ctx))
		return nil, fmt.Errorf("create indexes: %w", err)
	}
	return s, nil
}

// Close disconnects from MongoDB.
func (s *Mongo) Close(ctx context.Context) error {
	return s.client.Disconnect(ctx)
}

// Ping checks that MongoDB is reachable.
func (s *Mongo) Ping(ctx context.Context) error {
	return s.client.Ping(ctx, nil)
}

func (s *Mongo) createIndexes(ctx context.Context) error {
	userIndexes := []mongo.IndexModel{
		{
			Keys:    bson.D{{Key: "id", Value: 1}},
			Options: options.Index().SetUnique(true),
		},
		{
			Keys:    bson.D{{Key: "email", Value: 1}},
			Options: options.Index().SetUnique(true),
		},
	}
	if _, err := s.users.Indexes().CreateMany(ctx, userIndexes); err != nil {
		return fmt.Errorf("user indexes: %w", err)
	}

	noteIndexes := []mongo.IndexModel{
		{
			Keys:    bson.D{{Key: "id", Value: 1}},
			Options: options.Index().SetUnique(true),
		},
		// Serves listing a user's notes newest first.
		{Keys: bson.D{
			{Key: "user_id", Value: 1},
			{Key: "updated_at", Value: -1},
		}},
	}
	if _, err := s.notes.Indexes().CreateMany(ctx, noteIndexes); err != nil {
		return fmt.Errorf("note indexes: %w", err)
	}
	return nil
}

// CreateUser stores a new user. Duplicate emails surface as ErrConflict.
func (s *Mongo) CreateUser(ctx context.Context, u User) (User, error) {
	email := normalizeEmail(u.Email)
	if email == "" {
		return User{}, errors.New("store: email is required")
	}
	if u.ID == "" {
		u.ID = newID("usr")
	}
	u.Email = email
	if u.CreatedAt.IsZero() {
		u.CreatedAt = time.Now().UTC()
	}

	if _, err := s.users.InsertOne(ctx, mongoUser(u)); err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return User{}, ErrConflict
		}
		return User{}, err
	}
	return u, nil
}

// UserByID returns the user with the given ID.
func (s *Mongo) UserByID(ctx context.Context, id string) (User, error) {
	var doc mongoUser
	if err := s.users.FindOne(ctx, bson.M{"id": id}).Decode(&doc); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return User{}, ErrNotFound
		}
		return User{}, err
	}
	return doc.toUser(), nil
}

// UserByEmail returns the user with the given email, matched case-insensitively.
func (s *Mongo) UserByEmail(ctx context.Context, email string) (User, error) {
	var doc mongoUser
	if err := s.users.FindOne(ctx, bson.M{"email": normalizeEmail(email)}).Decode(&doc); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return User{}, ErrNotFound
		}
		return User{}, err
	}
	return doc.toUser(), nil
}

// ListNotes returns the user's notes, newest first, optionally filtered by
// query and capped at limit.
func (s *Mongo) ListNotes(ctx context.Context, userID, query string, limit int) ([]Note, error) {
	// Match the in-memory store: surrounding whitespace is not significant.
	query = strings.TrimSpace(query)

	filter := bson.M{"user_id": userID}
	if q := regexp.QuoteMeta(query); q != "" {
		re := bson.M{"$regex": q, "$options": "i"}
		filter["$or"] = bson.A{
			bson.M{"title": re},
			bson.M{"content": re},
		}
	}

	opts := options.Find().SetSort(bson.D{{Key: "updated_at", Value: -1}})
	if limit > 0 {
		opts.SetLimit(int64(limit))
	}

	cursor, err := s.notes.Find(ctx, filter, opts)
	if err != nil {
		return nil, err
	}
	defer func() { _ = cursor.Close(ctx) }()

	var docs []mongoNote
	if err := cursor.All(ctx, &docs); err != nil {
		return nil, err
	}

	notes := make([]Note, len(docs))
	for i, d := range docs {
		notes[i] = d.toNote()
	}
	return notes, nil
}

// CreateNote adds a note owned by userID.
func (s *Mongo) CreateNote(ctx context.Context, userID, title, content string) (Note, error) {
	now := time.Now().UTC()
	doc := mongoNote{
		ID:        newID("note"),
		UserID:    userID,
		Title:     title,
		Content:   content,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if _, err := s.notes.InsertOne(ctx, doc); err != nil {
		return Note{}, err
	}
	return doc.toNote(), nil
}

// NoteByID returns the note if it belongs to userID.
func (s *Mongo) NoteByID(ctx context.Context, userID, id string) (Note, error) {
	var doc mongoNote
	err := s.notes.FindOne(ctx, bson.M{"id": id, "user_id": userID}).Decode(&doc)
	if err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return Note{}, ErrNotFound
		}
		return Note{}, err
	}
	return doc.toNote(), nil
}

// UpdateNote applies the non-nil fields to the note.
func (s *Mongo) UpdateNote(ctx context.Context, userID, id string, title, content *string) (Note, error) {
	set := bson.M{"updated_at": time.Now().UTC()}
	if title != nil {
		set["title"] = *title
	}
	if content != nil {
		set["content"] = *content
	}

	opts := options.FindOneAndUpdate().SetReturnDocument(options.After)
	var doc mongoNote
	err := s.notes.FindOneAndUpdate(ctx,
		bson.M{"id": id, "user_id": userID},
		bson.M{"$set": set},
		opts,
	).Decode(&doc)
	if err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return Note{}, ErrNotFound
		}
		return Note{}, err
	}
	return doc.toNote(), nil
}

// DeleteNote removes the note if it belongs to userID.
func (s *Mongo) DeleteNote(ctx context.Context, userID, id string) error {
	res, err := s.notes.DeleteOne(ctx, bson.M{"id": id, "user_id": userID})
	if err != nil {
		return err
	}
	if res.DeletedCount == 0 {
		return ErrNotFound
	}
	return nil
}

func (d mongoUser) toUser() User { return User(d) }

func (d mongoNote) toNote() Note { return Note(d) }
