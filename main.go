package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
)

const (
	gitwatchDir = ".gitwatch"
	trackFile   = "track.json"
	indexFile    = "index.html"
)

type TrackData struct {
	Created   []string `json:"created"`
	Modified  []string `json:"modified"`
	Deleted   []string `json:"deleted"`
	Timestamp string   `json:"timestamp"`
	User      string   `json:"user"`
}

var (
	project = flag.String("project", "", "Project name (room concept).")
	user    = flag.String("user", "", "Display name of connected contributor.")
	key     = flag.String("key", "", "Shared secret key (like password).")
	port    = flag.String("port", "8313", "HTTP server port.")
)

func main() {
	flag.Parse()

	if *project == "" || *user == "" || *key == "" {
		log.Fatal("Missing required flags: --project, --user, --key")
	}

	if !isGitRepository() {
		log.Fatal("Current directory is not a Git repository.")
	}

	setupGitwatchDir()

	// Initial git status capture
	updateTrackFile()

	go watchFiles()

	startServer()
}

func isGitRepository() bool {
	cmd := exec.Command("git", "rev-parse", "--is-inside-work-tree")
	err := cmd.Run()
	return err == nil
}

func setupGitwatchDir() {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		log.Fatalf("Failed to get user home directory: %v", err)
	}
	gitwatchPath := filepath.Join(homeDir, gitwatchDir)

	if _, err := os.Stat(gitwatchPath); os.IsNotExist(err) {
		if err := os.Mkdir(gitwatchPath, 0755); err != nil {
			log.Fatalf("Failed to create ~/.gitwatch directory: %v", err)
		}
	}

	indexPath := filepath.Join(gitwatchPath, indexFile)
	if err := os.WriteFile(indexPath, []byte(defaultIndexHTML), 0644); err != nil {
		log.Fatalf("Failed to write index.html: %v", err)
	}

	trackPath := filepath.Join(gitwatchPath, trackFile)
	if _, err := os.Stat(trackPath); os.IsNotExist(err) {
		defaultTrack := TrackData{
			Created:   []string{},
			Modified:  []string{},
			Deleted:   []string{},
			Timestamp: time.Now().Format(time.RFC3339),
			User:      *user,
		}
		file, err := json.MarshalIndent(defaultTrack, "", "  ")
		if err != nil {
			log.Fatalf("Failed to marshal default track.json: %v", err)
		}
		if err := os.WriteFile(trackPath, file, 0644); err != nil {
			log.Fatalf("Failed to create track.json: %v", err)
		}
	}
}

func watchFiles() {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		log.Fatalf("Failed to create file watcher: %v", err)
	}
	defer watcher.Close()

	// Walk and watch all directories recursively
	cwd, _ := os.Getwd()
	err = filepath.Walk(cwd, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			name := info.Name()
			// Skip hidden dirs and common non-essential dirs
			if strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor" {
				return filepath.SkipDir
			}
			return watcher.Add(path)
		}
		return nil
	})
	if err != nil {
		log.Fatalf("Failed to walk directories: %v", err)
	}

	log.Println("Watching for file changes...")

	// Debounce: wait a bit after last event before running git status
	var debounceTimer *time.Timer

	for {
		select {
		case event, ok := <-watcher.Events:
			if !ok {
				return
			}

			// Skip .git directory changes
			if strings.Contains(event.Name, string(os.PathSeparator)+".git"+string(os.PathSeparator)) || strings.HasSuffix(event.Name, string(os.PathSeparator)+".git") {
				continue
			}

			// If a new directory is created, watch it too
			if event.Has(fsnotify.Create) {
				if info, err := os.Stat(event.Name); err == nil && info.IsDir() {
					name := info.Name()
					if !strings.HasPrefix(name, ".") && name != "node_modules" && name != "vendor" {
						watcher.Add(event.Name)
					}
				}
			}

			// Debounce: reset timer on each event, fire 500ms after last event
			if debounceTimer != nil {
				debounceTimer.Stop()
			}
			debounceTimer = time.AfterFunc(500*time.Millisecond, func() {
				updateTrackFile()
			})

		case err, ok := <-watcher.Errors:
			if !ok {
				return
			}
			log.Printf("Watcher error: %v", err)
		}
	}
}

func updateTrackFile() {
	status, err := getGitStatus()
	if err != nil {
		log.Printf("Error getting git status: %v", err)
		return
	}

	homeDir, _ := os.UserHomeDir()
	trackPath := filepath.Join(homeDir, gitwatchDir, trackFile)

	var oldStatus TrackData
	file, err := os.ReadFile(trackPath)
	if err == nil {
		json.Unmarshal(file, &oldStatus)
	}

	if !isStatusChanged(status, oldStatus) {
		return
	}

	status.Timestamp = time.Now().Format(time.RFC3339)
	status.User = *user

	newContent, err := json.MarshalIndent(status, "", "  ")
	if err != nil {
		log.Printf("Error marshalling new status: %v", err)
		return
	}

	if err := os.WriteFile(trackPath, newContent, 0644); err != nil {
		log.Printf("Error writing to track.json: %v", err)
		return
	}

	log.Println("Git status updated and written to track.json")
}

func getGitStatus() (TrackData, error) {
	cmd := exec.Command("git", "status", "--porcelain")
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	if err != nil {
		return TrackData{}, err
	}

	var created, modified, deleted []string
	lines := strings.Split(out.String(), "\n")
	for _, line := range lines {
		if len(line) > 2 {
			status := line[:2]
			file := strings.TrimSpace(line[3:])
			switch {
			case strings.HasPrefix(status, "??"):
				created = append(created, file)
			case status == " M" || status == "M " || status == "MM":
				modified = append(modified, file)
			case status == " D" || status == "D ":
				deleted = append(deleted, file)
			case strings.HasPrefix(status, "A"):
				created = append(created, file)
			case strings.HasPrefix(status, "R"):
				parts := strings.Split(line, "->")
				if len(parts) > 1 {
					modified = append(modified, strings.TrimSpace(parts[1]))
				}
			}
		}
	}

	return TrackData{Created: created, Modified: modified, Deleted: deleted}, nil
}

func isStatusChanged(newStatus, oldStatus TrackData) bool {
	if len(newStatus.Created) != len(oldStatus.Created) ||
		len(newStatus.Modified) != len(oldStatus.Modified) ||
		len(newStatus.Deleted) != len(oldStatus.Deleted) {
		return true
	}

	oldCreated := make(map[string]bool)
	for _, file := range oldStatus.Created {
		oldCreated[file] = true
	}
	for _, file := range newStatus.Created {
		if !oldCreated[file] {
			return true
		}
	}

	oldModified := make(map[string]bool)
	for _, file := range oldStatus.Modified {
		oldModified[file] = true
	}
	for _, file := range newStatus.Modified {
		if !oldModified[file] {
			return true
		}
	}

	oldDeleted := make(map[string]bool)
	for _, file := range oldStatus.Deleted {
		oldDeleted[file] = true
	}
	for _, file := range newStatus.Deleted {
		if !oldDeleted[file] {
			return true
		}
	}

	return false
}

func startServer() {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		log.Fatalf("Failed to get user home directory: %v", err)
	}
	gitwatchPath := filepath.Join(homeDir, gitwatchDir)

	http.Handle("/", http.FileServer(http.Dir(gitwatchPath)))

	http.HandleFunc("/track.json", func(w http.ResponseWriter, r *http.Request) {
		trackPath := filepath.Join(gitwatchPath, trackFile)
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		http.ServeFile(w, r, trackPath)
	})

	url := fmt.Sprintf("http://localhost:%s/%s?project=%s&key=%s&user=%s", *port, indexFile, *project, *key, *user)
	log.Printf("Visit %s to see realtime conflicts!", url)
	log.Fatal(http.ListenAndServe(":"+*port, nil))
}

const defaultIndexHTML = `<!DOCTYPE html>
<html lang="en">
<head>
    <meta charset="UTF-8">
    <meta name="viewport" content="width=device-width, initial-scale=1.0">
    <title>Gitwatch - File Collaboration Monitor</title>
    <link href="https://cdn.jsdelivr.net/npm/bootstrap@5.3.0/dist/css/bootstrap.min.css" rel="stylesheet">
    <link rel="stylesheet" href="https://cdn.jsdelivr.net/npm/bootstrap-icons@1.10.0/font/bootstrap-icons.css">
    <script src="https://cdn.jsdelivr.net/npm/alpinejs@3.x.x/dist/cdn.min.js" defer></script>
    <style>
        :root {
            --primary-color: #2962ff;
            --secondary-color: #0039cb;
            --light-bg: #f8f9fa;
            --card-shadow: 0 4px 12px rgba(0, 0, 0, 0.08);
            --transition: all 0.3s ease;
        }
        
        body {
            background-color: var(--light-bg);
            font-family: 'Segoe UI', Tahoma, Geneva, Verdana, sans-serif;
            color: #333;
        }
        
        .app-header {
            background: linear-gradient(135deg, var(--primary-color), var(--secondary-color));
            color: white;
            border-radius: 0 0 12px 12px;
            box-shadow: var(--card-shadow);
            margin-bottom: 2rem;
        }
        
        .card {
            border: none;
            border-radius: 12px;
            box-shadow: var(--card-shadow);
            transition: var(--transition);
        }
        
        .card:hover {
            box-shadow: 0 6px 16px rgba(0, 0, 0, 0.12);
        }
        
        .card-header {
            background: white;
            border-bottom: 1px solid rgba(0, 0, 0, 0.08);
            font-weight: 600;
            padding: 1rem 1.5rem;
            border-radius: 12px 12px 0 0 !important;
        }
        
        .file-item {
            padding: 0.9rem 1.5rem;
            border-bottom: 1px solid rgba(0, 0, 0, 0.06);
            transition: var(--transition);
        }
        
        .file-item:hover {
            background-color: rgba(41, 98, 255, 0.03);
        }
        
        .file-item:last-child {
            border-bottom: none;
        }
        
        .filename {
            font-family: 'SF Mono', 'Monaco', 'Inconsolata', 'Roboto Mono', monospace;
            font-size: 0.95rem;
            color: #2c3e50;
        }
        
        .badge {
            font-weight: 500;
            padding: 0.35em 0.65em;
            font-size: 0.75em;
            border-radius: 6px;
        }
        
        .status-indicator {
            width: 12px;
            height: 12px;
            border-radius: 50%;
            display: inline-block;
            margin-right: 8px;
        }
        
        .status-live {
            background-color: #4caf50;
            box-shadow: 0 0 0 0 rgba(76, 175, 80, 1);
            animation: pulse-green 2s infinite;
        }
        
        .user-pill {
            background: linear-gradient(135deg, #2962ff, #2196f3);
            color: white;
        }
        
        .other-user-pill {
            background-color: #f43434ff;
            color: #ffffffff;
        }
        
        .empty-state {
            padding: 3rem 1rem;
            text-align: center;
            color: #6c757d;
        }
        
        .empty-state i {
            font-size: 3rem;
            margin-bottom: 1rem;
            color: #dee2e6;
        }
        
        @keyframes pulse-green {
            0% {
                transform: scale(0.95);
                box-shadow: 0 0 0 0 rgba(76, 175, 80, 0.7);
            }
            
            70% {
                transform: scale(1);
                box-shadow: 0 0 0 10px rgba(76, 175, 80, 0);
            }
            
            100% {
                transform: scale(0.95);
                box-shadow: 0 0 0 0 rgba(76, 175, 80, 0);
            }
        }
        
        .last-updated {
            font-size: 0.8rem;
            color: #6c757d;
        }
    </style>
</head>
<body>
    <div class="app-header">
        <div class="container py-4">
            <div class="d-flex justify-content-between align-items-center">
                <div>
                    <h1 class="h3 mb-1"><i class="bi bi-git me-2"></i>Gitwatch</h1>
                    <p class="mb-0 opacity-75">Monitor file changes in real-time</p>
                </div>
                <div class="text-end">
                    <div class="d-inline-flex align-items-center bg-white bg-opacity-20 px-3 py-1 rounded-pill">
                        <span class="status-indicator status-live"></span>
                        <small class="text-success">Live</small>
                    </div>
                </div>
            </div>
        </div>
    </div>

    <div class="container mb-5" x-data="GitWatch()">
        <div class="row mb-4">
            <div class="col-md-6">
                <div class="card">
                    <div class="card-header d-flex align-items-center">
                        <i class="bi bi-info-circle me-2"></i> Project Information
                    </div>
                    <div class="card-body">
                        <div class="row">
                            <div class="col-sm-6 mb-3 mb-sm-0">
                                <label class="small text-muted mb-1">Project</label>
                                <p class="mb-0 fw-semibold" x-text="project || 'Not specified'"></p>
                            </div>
                            <div class="col-sm-6">
                                <label class="small text-muted mb-1">User</label>
                                <p class="mb-0 fw-semibold" x-text="user || 'Unknown'"></p>
                            </div>
                        </div>
                    </div>
                </div>
            </div>
            <div class="col-md-6">
                <div class="card h-100">
                    <div class="card-header d-flex align-items-center">
                        <i class="bi bi-activity me-2"></i> Connection Status
                    </div>
                    <div class="card-body d-flex align-items-center">
                        <div>
                            <div class="mb-1">Connected to real-time updates</div>
                            <div class="last-updated" x-text="'Last updated: ' + new Date().toLocaleTimeString()"></div>
                        </div>
                    </div>
                </div>
            </div>
        </div>

        <div class="card">
            <div class="card-header d-flex justify-content-between align-items-center">
                <div>
                    <i class="bi bi-file-earmark-diff me-2"></i> File Status
                </div>
				<div class="d-flex gap-2">
                    <input style="width: 20px;height:20px" name="send_alert" type="checkbox" x-model="send_alert"/> Send Alert
                </div>
                <div class="small text-muted" x-text="Object.keys(files).length + ' files with conflicts'"></div>
            </div>
            <div class="card-body p-0">
                <template x-if="Object.keys(files).length === 0">
                    <div class="empty-state">
                        <i class="bi bi-check-circle"></i>
                        <h4 class="h5">No file conflicts detected</h4>
                        <p class="px-3">When multiple users modify the same files, they will appear here.</p>
                    </div>
                </template>
                
                <template x-if="Object.keys(files).length > 0">
                    <ul class="list-group list-group-flush">
                        <template x-for="(users, file) in files" :key="file">
                            <li class="list-group-item file-item d-flex justify-content-between align-items-center bg-warning">
                                <div class="d-flex align-items-center">
                                    <i class="bi bi-file-text text-muted me-2"></i>
                                    <span class="filename" x-text="file"></span>
                                </div>
                                <div class="d-flex flex-wrap gap-1 justify-content-end">
                                    <template x-for="u in users" :key="u">
                                        <span class="badge"
                                              :class="u.startsWith(user+':') ? 'user-pill' : 'other-user-pill'" 
                                              x-text="u.split(':')[1] + ' by ' + u.split(':')[0]">
                                        </span>
                                    </template>
                                </div>
                            </li>
                        </template>
                    </ul>
                </template>
            </div>
        </div>
    </div>

    <script>
        function url_get(name, default_value='') {
            const urlParams = new URLSearchParams(window.location.search);
            return urlParams.get(name) || default_value;
        }
    </script>
    <script src="https://cdn.jsdelivr.net/npm/socket.io-client@2.4.0/dist/socket.io.js"></script>
    <script type="module">
        import Echo from 'https://cdn.jsdelivr.net/npm/laravel-echo@1.11.3/dist/echo.js';

        window.io = io;
        window.Echo = new Echo({
            broadcaster: 'socket.io',
            host: "https://echosocket.kenokivabe.com:443",
            transports: ['websocket'],
            auth: {
                headers: {
                    "X-Socket-Key": "29D777236783455A43FF8E8CA092166A",
                    "X-User-Id": Date.now(),
                    "X-User-Name": url_get("user", "unknown")
                },
            },
        });
    </script>
    <script>
        function GitWatch() {
            return {
                user_files: {},
                files: {},
                project: '',
                user: '',
                key: '',
                channel: null,
				send_alert : false,
				sent_messages : [],

                init() {
                    this.project = url_get("project");
                    this.key = url_get("key");
                    this.user = url_get("user");

                    setTimeout(() => {
                        this.channel = window.Echo.private("S31656.gitwatch")
                            .listenForWhisper("update", (e) => {
                                if (e.project === this.project && e.key === this.key) {
                                    this.updateFiles(e.data);
                                    document.querySelector('.last-updated').textContent = 
                                        'Last updated: ' + new Date().toLocaleTimeString();
                                }
                            });

                        this.fetchTrack();
                        setInterval(() => this.fetchTrack(), 10000);
                    }, 4000);
                },

                async fetchTrack() {
                    try {
                        const response = await fetch('/track.json?t=' + Date.now());
                        const data = await response.json();

                        this.updateFiles(data);
						this.channel
							.whisper('update', {
								project: this.project,
								key: this.key,
								data: data
							});
							
						document.querySelector('.last-updated').textContent = 'Last updated: ' + new Date().toLocaleTimeString();
                    } catch (e) {
                        console.error("Failed to fetch track.json", e);
                    }
                },

                updateFiles(data) {
                    const { user, created, modified, deleted } = data;
                    this.user_files[user] = {
                        created: created || [],
                        modified: modified || [],
                        deleted: deleted || []
                    };

                    this.displayTracks();
                },
                displayTracks() {
                    const fileMap = {};

                    for (const [user, changes] of Object.entries(this.user_files)) {
                        ['created', 'modified', 'deleted'].forEach(type => {
                            changes[type].forEach(file => {
                                if (!fileMap[file]) {
                                    fileMap[file] = [];
                                }
                                let action = user+":"+type;

                                if (!fileMap[file].includes(action)) {
                                    fileMap[file].push(action);
                                }
                            });
                        });
                    }

                    // Only keep files touched by 2+ different users
                    for (const file in fileMap) {
                        const uniqueUsers = new Set(fileMap[file].map(a => a.split(':')[0]));
                        if(uniqueUsers.size < 2) {
                            delete fileMap[file];
                        }
                    }

                    this.files = fileMap;

					if(this.send_alert) {
						this.sendAlert(this.files);
					}
                },
				sendAlert(files){
					let names = Object.keys(files);
					
					if(names.length > 0) {
						let message = names.length+" File conflicts detected for "+this.project+". Please check the Gitwatch dashboard."
						
						if(this.sent_messages.includes(message)) {
							return;
						}
						this.sent_messages.push(message);
						fetch("https://smspipe.eduplusbd.com/api/send-message/single", {
							method: "POST",
							headers: {
								"Content-Type": "application/json",
								"apiKey": "68b8730fc5778",
								"clientSecret": "4265ffff2bc678f965db1f42a27e1359f5d9edcc"
							},
							body: JSON.stringify({
								message: {
									identity_key: "gw_"+Math.floor(Math.random() * 1000000),
									body: message,
									is_unicode: "no",
									channels: {
										telegram: {
											system_id: "lt-313"
										}
									}
								},
								skip_rejected: "no",
								environment: "production"
							})
						})
							.then(response => response.json())
							.then(data => {
								console.log("Response from SMSPIPE:", data);
							})
							.catch(error => {
								console.error("Error sending SMS:", error);
							});
					}
				}
            };
        }
    </script>
</body>
</html>`
