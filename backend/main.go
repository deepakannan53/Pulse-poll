package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/gorilla/websocket"
	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"golang.org/x/crypto/bcrypt"
)

type AdminUser struct {
	Username     string    `bson:"username" json:"username"`
	PasswordHash string    `bson:"password_hash" json:"-"`
	Role         string    `bson:"role" json:"role"`
	CreatedAt    time.Time `bson:"created_at" json:"created_at"`
}

type PollOption struct {
	ID    string `bson:"id" json:"id"`
	Text  string `bson:"text" json:"text"`
	Votes int64  `bson:"votes" json:"votes"`
}

type Poll struct {
	ID          string       `bson:"_id" json:"id"`
	Title       string       `bson:"title" json:"title"`
	Description string       `bson:"description" json:"description"`
	Options     []PollOption `bson:"options" json:"options"`
	CreatedBy   string       `bson:"created_by" json:"created_by"`
	Active      bool         `bson:"active" json:"active"`
	CreatedAt   time.Time    `bson:"created_at" json:"created_at"`
	TotalVotes  int64        `bson:"-" json:"total_votes"`
}

type TunnelState struct {
	mu        sync.RWMutex
	Status    string `json:"status"`     // "starting", "connected", "offline"
	PublicURL string `json:"public_url"` // e.g., https://xyz.trycloudflare.com
	Provider  string `json:"provider"`   // "cloudflared", "localtunnel", or "local"
	Message   string `json:"message"`
	cmd       *exec.Cmd
}

func (t *TunnelState) Set(status, url, provider, msg string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.Status = status
	if url != "" {
		t.PublicURL = strings.TrimRight(url, "/")
	}
	if provider != "" {
		t.Provider = provider
	}
	t.Message = msg
}

func (t *TunnelState) Get() map[string]string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return map[string]string{
		"status":     t.Status,
		"public_url": t.PublicURL,
		"provider":   t.Provider,
		"message":    t.Message,
	}
}

var (
	mongoClient *mongo.Client
	db          *mongo.Database
	rdb         *redis.Client
	jwtSecret   []byte
	tunnel      = &TunnelState{Status: "offline", Provider: "local", Message: "Tunnel not started"}
	upgrader    = websocket.Upgrader{
		CheckOrigin: func(r *http.Request) bool { return true },
	}
)

type Hub struct {
	mu      sync.RWMutex
	clients map[string]map[*websocket.Conn]bool
}

var hub = &Hub{
	clients: make(map[string]map[*websocket.Conn]bool),
}

func (h *Hub) Add(pollID string, conn *websocket.Conn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.clients[pollID] == nil {
		h.clients[pollID] = make(map[*websocket.Conn]bool)
	}
	h.clients[pollID][conn] = true
}

func (h *Hub) Remove(pollID string, conn *websocket.Conn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.clients[pollID] != nil {
		delete(h.clients[pollID], conn)
		conn.Close()
	}
}

func (h *Hub) Broadcast(pollID string, payload []byte) {
	h.mu.RLock()
	conns := make([]*websocket.Conn, 0, len(h.clients[pollID]))
	for c := range h.clients[pollID] {
		conns = append(conns, c)
	}
	h.mu.RUnlock()

	for _, c := range conns {
		if err := c.WriteMessage(websocket.TextMessage, payload); err != nil {
			h.Remove(pollID, c)
		}
	}
}

func randomID(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func loadDotEnv(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	lines := strings.Split(string(data), "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) == 2 {
			key := strings.TrimSpace(parts[0])
			val := strings.Trim(strings.TrimSpace(parts[1]), `"'`)
			if os.Getenv(key) == "" {
				_ = os.Setenv(key, val)
			}
		}
	}
}

func ensureDefaultAdmin(ctx context.Context) {
	adminUser := os.Getenv("ADMIN_USERNAME")
	if adminUser == "" {
		adminUser = "admin"
	}
	adminPass := os.Getenv("ADMIN_PASSWORD")
	if adminPass == "" {
		adminPass = "admin123"
	}

	coll := db.Collection("admins")
	var existing AdminUser
	err := coll.FindOne(ctx, bson.M{"username": adminUser}).Decode(&existing)
	if err == mongo.ErrNoDocuments {
		hash, _ := bcrypt.GenerateFromPassword([]byte(adminPass), bcrypt.DefaultCost)
		_, insertErr := coll.InsertOne(ctx, AdminUser{
			Username:     adminUser,
			PasswordHash: string(hash),
			Role:         "admin",
			CreatedAt:    time.Now().UTC(),
		})
		if insertErr != nil {
			log.Printf("Warning: could not seed default admin: %v", insertErr)
		} else {
			log.Printf("Seeded Admin account -> username: %s", adminUser)
		}
	}
}

// Built-in Port Forwarding Engine (spawns cloudflared or npx localtunnel automatically)
func startBuiltinTunnel(port string) {
	tunnel.mu.Lock()
	if tunnel.cmd != nil && tunnel.cmd.Process != nil {
		_ = tunnel.cmd.Process.Kill()
	}
	tunnel.mu.Unlock()

	tunnel.Set("starting", "", "detecting", "Initializing built-in public port forwarder...")

	urlRegex := regexp.MustCompile(`https://[a-zA-Z0-9.-]+\.(trycloudflare\.com|loca\.lt)`)

	// Strategy 1: cloudflared quick tunnel (zero-account, instant HTTPS + WSS)
	if cfPath, err := exec.LookPath("cloudflared"); err == nil {
		cmd := exec.Command(cfPath, "tunnel", "--url", "http://localhost:"+port, "--no-autoupdate")
		stderr, _ := cmd.StderrPipe()
		stdout, _ := cmd.StdoutPipe()
		if err := cmd.Start(); err == nil {
			tunnel.mu.Lock()
			tunnel.cmd = cmd
			tunnel.mu.Unlock()
			tunnel.Set("starting", "", "cloudflared", "Negotiating Cloudflare edge tunnel...")
			go scanTunnelOutput(io.MultiReader(stdout, stderr), urlRegex, "cloudflared")
			return
		}
	}

	// Strategy 2: npx localtunnel fallback (uses existing Node.js installation)
	npxName := "npx"
	if _, err := exec.LookPath("npx.cmd"); err == nil {
		npxName = "npx.cmd"
	}
	if npxPath, err := exec.LookPath(npxName); err == nil {
		cmd := exec.Command(npxPath, "--yes", "localtunnel", "--port", port)
		stdout, _ := cmd.StdoutPipe()
		stderr, _ := cmd.StderrPipe()
		if err := cmd.Start(); err == nil {
			tunnel.mu.Lock()
			tunnel.cmd = cmd
			tunnel.mu.Unlock()
			tunnel.Set("starting", "", "localtunnel", "Negotiating LocalTunnel public URL...")
			go scanTunnelOutput(io.MultiReader(stdout, stderr), urlRegex, "localtunnel")
			return
		}
	}

	tunnel.Set("offline", "http://localhost:"+port, "local", "No tunnel binary found; running in local LAN mode.")
}

func scanTunnelOutput(r io.Reader, re *regexp.Regexp, provider string) {
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := scanner.Text()
		if match := re.FindString(line); match != "" {
			tunnel.Set("connected", match, provider, "Public port forwarding active")
			log.Printf("============================================================")
			log.Printf("PUBLIC SHAREABLE URL (%s): %s", provider, match)
			log.Printf("============================================================")
		}
	}
}

func adminAuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		authHeader := c.GetHeader("Authorization")
		if !strings.HasPrefix(authHeader, "Bearer ") {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Admin authentication required"})
			return
		}
		tokenStr := strings.TrimPrefix(authHeader, "Bearer ")
		claims := jwt.MapClaims{}
		token, err := jwt.ParseWithClaims(tokenStr, claims, func(t *jwt.Token) (interface{}, error) {
			return jwtSecret, nil
		})
		if err != nil || !token.Valid || claims["role"] != "admin" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Invalid or expired admin session"})
			return
		}
		c.Set("admin_username", claims["username"])
		c.Next()
	}
}

func enrichPollFromRedis(ctx context.Context, poll *Poll) {
	key := "poll:counts:" + poll.ID
	counts, err := rdb.HGetAll(ctx, key).Result()
	var total int64
	for i := range poll.Options {
		if err == nil {
			if valStr, ok := counts[poll.Options[i].ID]; ok {
				var v int64
				fmt.Sscanf(valStr, "%d", &v)
				poll.Options[i].Votes = v
			}
		}
		total += poll.Options[i].Votes
	}
	poll.TotalVotes = total
}

func startRedisPubSub(ctx context.Context) {
	pubsub := rdb.PSubscribe(ctx, "poll:updates:*")
	ch := pubsub.Channel()
	for msg := range ch {
		pollID := strings.TrimPrefix(msg.Channel, "poll:updates:")
		hub.Broadcast(pollID, []byte(msg.Payload))
	}
}

func main() {
	loadDotEnv(".env")

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	mongoURI := os.Getenv("MONGO_URI")
	mongoDBName := os.Getenv("MONGO_DB")
	if mongoDBName == "" {
		mongoDBName = "pulse_polling"
	}
	redisURL := os.Getenv("REDIS_URL")
	secret := os.Getenv("JWT_SECRET")
	if secret == "" {
		secret = "pulse_secret_2026"
	}
	jwtSecret = []byte(secret)

	if mongoURI == "" || redisURL == "" {
		log.Fatal("MONGO_URI and REDIS_URL must be configured in backend/.env")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	var err error
	mongoClient, err = mongo.Connect(ctx, options.Client().ApplyURI(mongoURI))
	if err != nil {
		log.Fatalf("MongoDB connection error: %v", err)
	}
	if err := mongoClient.Ping(ctx, nil); err != nil {
		log.Fatalf("MongoDB ping failed: %v", err)
	}
	db = mongoClient.Database(mongoDBName)
	log.Printf("Connected to MongoDB: %s", mongoDBName)

	opt, err := redis.ParseURL(redisURL)
	if err != nil {
		log.Fatalf("Invalid REDIS_URL: %v", err)
	}
	rdb = redis.NewClient(opt)
	if err := rdb.Ping(ctx).Err(); err != nil {
		log.Fatalf("Redis ping failed: %v", err)
	}
	log.Printf("Connected to Redis realtime engine")

	ensureDefaultAdmin(context.Background())
	go startRedisPubSub(context.Background())

	if strings.ToLower(os.Getenv("AUTO_TUNNEL")) != "false" {
		go startBuiltinTunnel(port)
	}

	gin.SetMode(gin.ReleaseMode)
	r := gin.Default()
	r.Use(cors.New(cors.Config{
		AllowAllOrigins:  true,
		AllowMethods:     []string{"GET", "POST", "PATCH", "DELETE", "OPTIONS"},
		AllowHeaders:     []string{"Origin", "Content-Type", "Authorization"},
		AllowCredentials: true,
	}))

	// Health & Built-in Tunnel Status Endpoints
	r.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"status": "ok",
			"stack":  "Go-Gin + MongoDB + Redis + Built-in Tunnel",
			"tunnel": tunnel.Get(),
		})
	})

	r.GET("/api/tunnel", func(c *gin.Context) {
		info := tunnel.Get()
		if info["public_url"] == "" {
			scheme := "http"
			if c.Request.TLS != nil || c.GetHeader("X-Forwarded-Proto") == "https" {
				scheme = "https"
			}
			info["public_url"] = fmt.Sprintf("%s://%s", scheme, c.Request.Host)
		}
		c.JSON(http.StatusOK, info)
	})

	r.POST("/api/tunnel/restart", adminAuthMiddleware(), func(c *gin.Context) {
		go startBuiltinTunnel(port)
		c.JSON(http.StatusOK, gin.H{"message": "Restarting built-in port forwarder..."})
	})

	// Admin Authentication (Admin ONLY - Voters never log in)
	r.POST("/api/admin/login", func(c *gin.Context) {
		var req struct {
			Username string `json:"username" binding:"required"`
			Password string `json:"password" binding:"required"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Username and password required"})
			return
		}

		var admin AdminUser
		err := db.Collection("admins").FindOne(context.Background(), bson.M{"username": strings.TrimSpace(req.Username)}).Decode(&admin)
		if err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid admin credentials"})
			return
		}

		if err := bcrypt.CompareHashAndPassword([]byte(admin.PasswordHash), []byte(req.Password)); err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid admin credentials"})
			return
		}

		token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
			"username": admin.Username,
			"role":     "admin",
			"exp":      time.Now().Add(24 * time.Hour).Unix(),
		})
		tokenStr, _ := token.SignedString(jwtSecret)
		c.JSON(http.StatusOK, gin.H{
			"token":    tokenStr,
			"username": admin.Username,
			"role":     "admin",
		})
	})

	// Public User (Voter) Endpoints - Zero Login Required
	r.GET("/api/polls", func(c *gin.Context) {
		cursor, err := db.Collection("polls").Find(context.Background(), bson.M{}, options.Find().SetSort(bson.D{{Key: "created_at", Value: -1}}))
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch polls"})
			return
		}
		defer cursor.Close(context.Background())

		var polls []Poll
		if err := cursor.All(context.Background(), &polls); err != nil {
			polls = []Poll{}
		}
		if polls == nil {
			polls = []Poll{}
		}
		for i := range polls {
			enrichPollFromRedis(context.Background(), &polls[i])
		}
		c.JSON(http.StatusOK, polls)
	})

	r.GET("/api/polls/:id", func(c *gin.Context) {
		pollID := c.Param("id")
		var poll Poll
		err := db.Collection("polls").FindOne(context.Background(), bson.M{"_id": pollID}).Decode(&poll)
		if err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "Poll not found"})
			return
		}
		enrichPollFromRedis(context.Background(), &poll)
		c.JSON(http.StatusOK, poll)
	})

	// Passwordless User Vote Submission (1 vote per device/voter fingerprint)
	r.POST("/api/polls/:id/vote", func(c *gin.Context) {
		pollID := c.Param("id")
		var req struct {
			OptionID string `json:"option_id" binding:"required"`
			VoterID  string `json:"voter_id"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "option_id is required"})
			return
		}

		var poll Poll
		if err := db.Collection("polls").FindOne(context.Background(), bson.M{"_id": pollID}).Decode(&poll); err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "Poll not found"})
			return
		}
		if !poll.Active {
			c.JSON(http.StatusForbidden, gin.H{"error": "This poll has been closed by the Admin"})
			return
		}

		voterToken := strings.TrimSpace(req.VoterID)
		if voterToken == "" {
			voterToken = c.ClientIP()
		}

		voterSetKey := "poll:voters:" + pollID
		added, err := rdb.SAdd(context.Background(), voterSetKey, voterToken).Result()
		if err == nil && added == 0 {
			c.JSON(http.StatusConflict, gin.H{"error": "You have already voted in this poll"})
			return
		}

		countsKey := "poll:counts:" + pollID
		if err := rdb.HIncrBy(context.Background(), countsKey, req.OptionID, 1).Err(); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to record vote"})
			return
		}

		enrichPollFromRedis(context.Background(), &poll)
		payload, _ := json.Marshal(poll)
		_ = rdb.Publish(context.Background(), "poll:updates:"+pollID, payload).Err()

		// Async backup to MongoDB
		go func(p Poll) {
			_, _ = db.Collection("polls").UpdateOne(
				context.Background(),
				bson.M{"_id": p.ID},
				bson.M{"$set": bson.M{"options": p.Options}},
			)
		}(poll)

		c.JSON(http.StatusOK, poll)
	})

	// Admin-Only Poll Management Endpoints
	adminRoutes := r.Group("/api/admin", adminAuthMiddleware())
	{
		adminRoutes.POST("/polls", func(c *gin.Context) {
			var req struct {
				Title       string   `json:"title" binding:"required"`
				Description string   `json:"description"`
				Options     []string `json:"options" binding:"required"`
			}
			if err := c.ShouldBindJSON(&req); err != nil || len(req.Options) < 2 {
				c.JSON(http.StatusBadRequest, gin.H{"error": "Title and at least 2 options are required"})
				return
			}

			pollID := randomID(4) // Short 8-char shareable code
			opts := make([]PollOption, 0, len(req.Options))
			countsMap := make(map[string]interface{})
			for i, text := range req.Options {
				trimmed := strings.TrimSpace(text)
				if trimmed == "" {
					continue
				}
				optID := fmt.Sprintf("opt_%d", i+1)
				opts = append(opts, PollOption{ID: optID, Text: trimmed, Votes: 0})
				countsMap[optID] = 0
			}

			adminName, _ := c.Get("admin_username")
			poll := Poll{
				ID:          pollID,
				Title:       strings.TrimSpace(req.Title),
				Description: strings.TrimSpace(req.Description),
				Options:     opts,
				CreatedBy:   fmt.Sprintf("%v", adminName),
				Active:      true,
				CreatedAt:   time.Now().UTC(),
			}

			if _, err := db.Collection("polls").InsertOne(context.Background(), poll); err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save poll"})
				return
			}
			_ = rdb.HSet(context.Background(), "poll:counts:"+pollID, countsMap).Err()

			c.JSON(http.StatusCreated, poll)
		})

		adminRoutes.PATCH("/polls/:id/toggle", func(c *gin.Context) {
			pollID := c.Param("id")
			var poll Poll
			if err := db.Collection("polls").FindOne(context.Background(), bson.M{"_id": pollID}).Decode(&poll); err != nil {
				c.JSON(http.StatusNotFound, gin.H{"error": "Poll not found"})
				return
			}
			newState := !poll.Active
			_, _ = db.Collection("polls").UpdateOne(context.Background(), bson.M{"_id": pollID}, bson.M{"$set": bson.M{"active": newState}})
			poll.Active = newState
			enrichPollFromRedis(context.Background(), &poll)
			payload, _ := json.Marshal(poll)
			_ = rdb.Publish(context.Background(), "poll:updates:"+pollID, payload).Err()
			c.JSON(http.StatusOK, poll)
		})

		adminRoutes.DELETE("/polls/:id", func(c *gin.Context) {
			pollID := c.Param("id")
			_, _ = db.Collection("polls").DeleteOne(context.Background(), bson.M{"_id": pollID})
			_ = rdb.Del(context.Background(), "poll:counts:"+pollID, "poll:voters:"+pollID).Err()
			c.JSON(http.StatusOK, gin.H{"deleted": pollID})
		})
	}

	// Real-Time WebSocket Stream
	r.GET("/ws/:id", func(c *gin.Context) {
		pollID := c.Param("id")
		conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
		if err != nil {
			return
		}
		hub.Add(pollID, conn)
		defer hub.Remove(pollID, conn)

		var poll Poll
		if err := db.Collection("polls").FindOne(context.Background(), bson.M{"_id": pollID}).Decode(&poll); err == nil {
			enrichPollFromRedis(context.Background(), &poll)
			initial, _ := json.Marshal(poll)
			_ = conn.WriteMessage(websocket.TextMessage, initial)
		}

		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				break
			}
		}
	})

	// Unified Single-Port Frontend Serving (serves built React app from ../frontend/dist)
	distPath := filepath.Join("..", "frontend", "dist")
	r.NoRoute(func(c *gin.Context) {
		reqPath := c.Request.URL.Path
		if strings.HasPrefix(reqPath, "/api/") || strings.HasPrefix(reqPath, "/ws/") {
			c.JSON(http.StatusNotFound, gin.H{"error": "Endpoint not found"})
			return
		}
		fullPath := filepath.Join(distPath, filepath.Clean(reqPath))
		if info, err := os.Stat(fullPath); err == nil && !info.IsDir() {
			c.File(fullPath)
			return
		}
		indexFile := filepath.Join(distPath, "index.html")
		if _, err := os.Stat(indexFile); err == nil {
			c.File(indexFile)
			return
		}
		c.String(http.StatusOK, "PULSE Backend Running. Build frontend (npm run build) or run Vite dev server on :5173.")
	})

	log.Printf("PULSE Go Backend & Unified Gateway listening on :%s", port)
	if err := r.Run(":" + port); err != nil {
		log.Fatal(err)
	}
}
