package server

import (
	"bufio"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"math"
	"net"
	"strconv"
	"strings"
	"time"

	"flag"
	"sync"
)

type Memory struct {
	mu       sync.RWMutex
	KVMap    map[string]string
	Expirity map[string]time.Time
}

func (m *Memory) SetKey(array *RespArray) error {
	//we get the value
	//message := echoMessage(array)

	if array.Length < 3 {
		return errors.New("wrong number of arguments for 'set' command")
	}
	var expEn time.Time
	for i := 3; i < array.Length; i++ {
		opt := strings.ToUpper(array.Elements[i].Message)
		if (opt == "EX" || opt == "PX") && (i+1 < array.Length) {
			duration, err := strconv.Atoi(array.Elements[i+1].Message)
			if err != nil {
				return err
			}
			var value time.Duration
			switch opt {
			case "EX":
				value = time.Second
			case "PX":
				value = time.Millisecond
			}

			expEn = time.Now().Add(time.Duration(duration) * value)

		}

	}

	key, value := array.Elements[1].Message, array.Elements[2].Message

	m.mu.Lock()
	defer m.mu.Unlock()

	m.KVMap[key] = value

	if !expEn.IsZero() {
		m.Expirity[key] = expEn
	}

	return nil
}

func (m *Memory) GetKey(array *RespArray) (string, bool) {
	//we get the value
	//message := echoMessage(array)

	//check if there is a expiration

	m.mu.Lock()
	defer m.mu.Unlock()
	key := array.Elements[1].Message
	expVar, exists := m.Expirity[key]

	if exists && time.Now().After(expVar) {
		delete(m.KVMap, key)
		delete(m.Expirity, key)
		return "", false
	}

	v, ok := m.KVMap[key]

	return v, ok
}

func (m *Memory) GetTTL(array *RespArray) string {

	if array.Length < 2 {
		return "-ERR invalid command"
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	key := array.Elements[1].Message
	_, ok := m.KVMap[key]
	if !ok {
		return "-2"
	}
	expIn, hasExp := m.Expirity[key]
	if ok && !hasExp {
		return "-1"
	}

	if hasExp && time.Now().After(expIn) {
		delete(m.KVMap, key)
		delete(m.Expirity, key)
		return "-2"
	}

	//convert time to expire in left seconds
	leftS := int(math.Round(time.Until(expIn).Seconds()))

	return fmt.Sprintf("%d", leftS)

}

func (m *Memory) SetExpire(array *RespArray) (string, error) {

	//I need to know if the key exists
	m.mu.Lock()
	defer m.mu.Unlock()
	key := array.Elements[1].Message
	secondStr := array.Elements[2].Message
	_, ok := m.KVMap[key]
	if !ok {
		return "0", nil
	}

	//Has Expire
	expIn, hasExp := m.Expirity[key]
	if hasExp && time.Now().After(expIn) {
		delete(m.KVMap, key)
		delete(m.Expirity, key)
		return "", nil
	}

	seconds, err := strconv.Atoi(secondStr)
	if err != nil {
		return "0", err
	}
	//Set expire
	expEn := time.Now().Add(time.Duration(seconds) * time.Second)

	m.Expirity[key] = expEn

	return "1", nil
}

func (m *Memory) ExpireSweep() {
	m.mu.Lock()
	defer m.mu.Unlock()
	//get 20 elements that have expire
	var nElements int = 0
	for key, value := range m.Expirity {
		//evaluate expire 	and eliminate if they have expire
		if time.Now().After(value) {
			delete(m.Expirity, key)
			delete(m.KVMap, key)
		}
		if nElements >= 20 {
			break
		}
		nElements++
	}

}

func (m *Memory) DeleteKey(array *RespArray) string {

	if array.Length < 2 {
		return "0"
	}

	var delKeys int = 0

	m.mu.Lock()
	defer m.mu.Unlock()
	for _, key := range array.Elements[1:] {
		_, ok := m.KVMap[key.Message]
		if ok {
			delete(m.KVMap, key.Message)
			delete(m.Expirity, key.Message)

			delKeys += 1
		}
	}

	delKeysStr := strconv.Itoa(delKeys)

	return delKeysStr

}

func (m *Memory) ExistsKey(array *RespArray) string {

	if array.Length < 2 {
		return "0"
	}
	var exist int

	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, key := range array.Elements[1:] {

		if _, ok := m.KVMap[key.Message]; ok {

			if expIn, okExp := m.Expirity[key.Message]; okExp {
				if time.Now().After(expIn) {
					continue
				}
			}
			exist += 1

		}

	}

	existStr := strconv.Itoa(exist)

	return existStr

}

type Server struct {
	store *Memory
}

func Start() {

	var port = flag.String("port", "6379", "tcp port flag")
	flag.Parse()
	//default redis port
	redisPort := ":" + *port

	httpPortInt, err := strconv.Atoi(*port)
	if err != nil {
		log.Fatalf("invalid port: %v", err) // o return, según cómo manejes errores en Start
	}
	httpPortInt += 1000

	httpPortStr := strconv.Itoa(httpPortInt)

	//listen on server socket, network endpoint IP+Port
	listener, err := net.Listen("tcp", redisPort)
	if err != nil {
		fmt.Println(err)
		return
	}
	defer listener.Close()

	slog.Info("server is listening on", "port", *port)

	server := Server{store: &Memory{
		mu:       sync.RWMutex{},
		KVMap:    make(map[string]string),
		Expirity: make(map[string]time.Time),
	},
	}

	//define concurrent http communication between api nodes
	go func() {
		Health(httpPortStr)
	}()

	//define ticker for active expire
	ticker := time.NewTicker(time.Millisecond * 200)
	defer ticker.Stop()

	go func() {
		for range ticker.C {
			server.store.ExpireSweep()
		}
	}()

	//We implement multiple clients concurrently
	for {

		conn, err := listener.Accept()
		if err != nil {
			slog.Error("listener#error", "error", err)
			continue
		}
		slog.Info("accepted#connection", "socket", conn.LocalAddr())

		go server.handleConnection(conn)

	}

}

func (s *Server) handleConnection(conn net.Conn) {
	defer conn.Close()

	reader := bufio.NewReader(conn)
	for {
		message, err := s.handleResp(reader)
		if err != nil {
			conn.Write(EncodeError(err.Error()))
			continue
		}
		conn.Write(message)
	}
}

func (s *Server) handleResp(reader *bufio.Reader) ([]byte, error) {

	respArray, err := ParseArray(reader)
	if err != nil {
		return nil, err
	}

	if respArray.Length == 0 {
		return nil, errors.New("invalid array")
	}

	command := respArray.Elements[0].Message

	switch command {
	case "PING":
		return EncodeSimpleString("PONG"), nil
	case "ECHO":
		return EncodeSimpleString(echoMessage(respArray)), nil
	case "SET":
		err := s.store.SetKey(respArray)
		if err != nil {
			return nil, err
		}
		return EncodeSimpleString("OK"), nil
	case "GET":
		value, ok := s.store.GetKey(respArray)
		if !ok {
			return EncodeNull(), nil
		}
		return EncodeString(value), nil

	case "TTL":
		s := s.store.GetTTL(respArray)
		return EncodeInteger(s), nil
	case "EXPIRE":
		s, err := s.store.SetExpire(respArray)
		if err != nil {
			return nil, err
		}
		return EncodeInteger(s), nil
	case "DEL":
		deleted := s.store.DeleteKey(respArray)
		return EncodeInteger(deleted), nil
	case "EXISTS":
		exist := s.store.ExistsKey(respArray)

		return EncodeInteger(exist), nil
	default:
		return nil, errors.New("unknown command")
	}
}

func echoMessage(array *RespArray) string {
	var resp string
	if array.Length > 1 {
		for i := 1; i < array.Length; i++ {
			if i == 1 {
				resp = array.Elements[i].Message
			} else {
				resp = fmt.Sprintf("%s %s", resp, array.Elements[i].Message)
			}
		}
	}

	return resp
}
