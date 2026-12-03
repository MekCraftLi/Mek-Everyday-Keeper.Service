package energy

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	msgHandshakeReq   = 0x00
	msgHandshakeResp  = 0x01
	msgEncryptedResp  = 0x03
	msgEncryptedReq   = 0x06
	queryStatusHex    = "aa20ac00000000000303418100ff0000000000000000000000000000000001abc1"
	queryNewProtoHex  = "aa22ac00000000000303b10a420018001500170033024b000a000900cd002c020284d7"
	queryPowerHex     = "aa11ac00000000000303412101440001098c"
)

var (
	mideaAESKey = [16]byte{0x6a, 0x92, 0xef, 0x40, 0x6b, 0xad, 0x2f, 0x03, 0x59, 0xba, 0xad, 0x99, 0x41, 0x71, 0xea, 0x6d}
	mideaSalt   = [36]byte{
		0x78, 0x68, 0x64, 0x69, 0x77, 0x6a, 0x6e, 0x63, 0x68, 0x65, 0x6b, 0x64, 0x34, 0x64, 0x35, 0x31,
		0x32, 0x63, 0x68, 0x64, 0x6a, 0x78, 0x35, 0x64, 0x38, 0x65, 0x34, 0x63, 0x33, 0x39, 0x34, 0x44,
		0x32, 0x44, 0x37, 0x53,
	}
)

type AcQueryError struct {
	Message   string
	ErrorType string
}

func (e *AcQueryError) Error() string { return e.Message }

type AcReading struct {
	DeviceName      string
	IPAddress       string
	PowerOn         *bool
	Mode            *int64
	ModeName        *string
	TargetTemp      *float64
	IndoorTemp      *float64
	OutdoorTemp     *float64
	FanSpeed        *int64
	EcoMode         *bool
	AuxHeating      *bool
	RealtimePowerW  *float64
	TotalEnergyKwh  *float64
	RawAttributes   map[string]any
}

func acModeName(powerOn *bool, mode *int64) *string {
	if powerOn != nil && !*powerOn {
		s := "关闭"
		return &s
	}
	if mode == nil {
		return nil
	}
	var s string
	switch *mode {
	case 0:
		s = "关闭"
	case 1:
		s = "自动"
	case 2:
		s = "制冷"
	case 3:
		s = "抽湿"
	case 4:
		s = "制热"
	case 5:
		s = "送风"
	default:
		s = fmt.Sprintf("模式%d", *mode)
	}
	return &s
}

type localSecurity struct {
	tcpKey       []byte
	requestCount uint16
}

func newLocalSecurity() *localSecurity {
	return &localSecurity{tcpKey: make([]byte, 32)}
}

func aesECBEncryptPKCS7(raw []byte) ([]byte, error) {
	blk, err := aes.NewCipher(mideaAESKey[:])
	if err != nil {
		return nil, err
	}
	padLen := aes.BlockSize - (len(raw) % aes.BlockSize)
	padded := make([]byte, len(raw)+padLen)
	copy(padded, raw)
	for i := len(raw); i < len(padded); i++ {
		padded[i] = byte(padLen)
	}
	out := make([]byte, len(padded))
	for off := 0; off < len(padded); off += aes.BlockSize {
		blk.Encrypt(out[off:off+aes.BlockSize], padded[off:off+aes.BlockSize])
	}
	return out, nil
}

func aesECBDecryptPKCS7(raw []byte) ([]byte, error) {
	if len(raw) == 0 || len(raw)%aes.BlockSize != 0 {
		return nil, errors.New("invalid AES-ECB block len")
	}
	blk, err := aes.NewCipher(mideaAESKey[:])
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(raw))
	for off := 0; off < len(raw); off += aes.BlockSize {
		blk.Decrypt(out[off:off+aes.BlockSize], raw[off:off+aes.BlockSize])
	}
	padLen := int(out[len(out)-1])
	if padLen == 0 || padLen > aes.BlockSize || padLen > len(out) {
		return nil, errors.New("invalid PKCS7 padding")
	}
	for i := len(out) - padLen; i < len(out); i++ {
		if int(out[i]) != padLen {
			return nil, errors.New("bad PKCS7 padding")
		}
	}
	return out[:len(out)-padLen], nil
}

func aesCBCEncryptNoPad(raw, key []byte) ([]byte, error) {
	if len(raw)%aes.BlockSize != 0 {
		return nil, errors.New("cbc encrypt non-block len")
	}
	blk, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	iv := make([]byte, aes.BlockSize)
	out := make([]byte, len(raw))
	cipher.NewCBCEncrypter(blk, iv).CryptBlocks(out, raw)
	return out, nil
}

func aesCBCDecryptNoPad(raw, key []byte) ([]byte, error) {
	if len(raw)%aes.BlockSize != 0 {
		return nil, errors.New("cbc decrypt non-block len")
	}
	blk, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	iv := make([]byte, aes.BlockSize)
	out := make([]byte, len(raw))
	cipher.NewCBCDecrypter(blk, iv).CryptBlocks(out, raw)
	return out, nil
}

func encode32Data(raw []byte) [16]byte {
	h := md5.New()
	h.Write(raw)
	h.Write(mideaSalt[:])
	var sum [16]byte
	copy(sum[:], h.Sum(nil))
	return sum
}

func (s *localSecurity) setTCPKey(resp, key []byte) error {
	if string(resp) == "ERROR" {
		return errors.New("device returned ERROR during handshake")
	}
	if len(resp) != 64 || (len(key) != 16 && len(key) != 32) {
		return fmt.Errorf("unexpected handshake payload len %d (key %d)", len(resp), len(key))
	}
	plain, err := aesCBCDecryptNoPad(resp[:32], key)
	if err != nil {
		return err
	}
	dig := sha256.Sum256(plain)
	if !bytes.Equal(dig[:], resp[32:64]) {
		return errors.New("handshake signature mismatch")
	}
	s.tcpKey = make([]byte, len(key))
	for i := range key {
		s.tcpKey[i] = plain[i] ^ key[i]
	}
	s.requestCount = 0
	return nil
}

func (s *localSecurity) encode8370(data []byte, msgType byte) ([]byte, error) {
	size := len(data)
	padding := 0
	payload := append([]byte(nil), data...)
	encrypted := msgType == msgEncryptedResp || msgType == msgEncryptedReq
	if encrypted && (size+2)%16 != 0 {
		padding = 16 - ((size + 2) & 0x0F)
		size += padding + 32
		pad := make([]byte, padding)
		_, _ = rand.Read(pad)
		payload = append(payload, pad...)
	} else if encrypted {
		size += 32
	}

	header := []byte{0x83, 0x70, byte(size >> 8), byte(size), 0x20, byte((padding << 4) | int(msgType&0x0F))}
	body := make([]byte, 2+len(payload))
	binary.BigEndian.PutUint16(body[:2], s.requestCount)
	copy(body[2:], payload)
	s.requestCount++

	if !encrypted {
		return append(header, body...), nil
	}
	signInput := append(append([]byte(nil), header...), body...)
	sign := sha256.Sum256(signInput)
	enc, err := aesCBCEncryptNoPad(body, s.tcpKey)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(header)+len(enc)+32)
	out = append(out, header...)
	out = append(out, enc...)
	out = append(out, sign[:]...)
	return out, nil
}

func (s *localSecurity) decode8370(data []byte) ([][]byte, []byte, error) {
	buf := data
	var msgs [][]byte
	for len(buf) >= 6 {
		if buf[0] != 0x83 || buf[1] != 0x70 {
			return nil, nil, errors.New("not an 8370 message")
		}
		size := int(binary.BigEndian.Uint16(buf[2:4])) + 8
		if len(buf) < size {
			break
		}
		header := buf[:6]
		if header[4] != 0x20 {
			return nil, nil, errors.New("missing 0x20 byte 4 in 8370")
		}
		padding := int(header[5] >> 4)
		msgType := header[5] & 0x0F
		frameBody := buf[6:size]
		if msgType == msgEncryptedResp || msgType == msgEncryptedReq {
			if len(frameBody) < 32 {
				return nil, nil, errors.New("8370 encrypted frame too short")
			}
			encPart := frameBody[:len(frameBody)-32]
			sign := frameBody[len(frameBody)-32:]
			plain, err := aesCBCDecryptNoPad(encPart, s.tcpKey)
			if err != nil {
				return nil, nil, err
			}
			signInput := append(append([]byte(nil), header...), plain...)
			expected := sha256.Sum256(signInput)
			if !bytes.Equal(expected[:], sign) {
				return nil, nil, errors.New("8370 signature mismatch")
			}
			if padding > 0 && len(plain) >= padding {
				plain = plain[:len(plain)-padding]
			}
			if len(plain) > 2 {
				msgs = append(msgs, plain[2:])
			}
		} else if len(frameBody) > 2 {
			msgs = append(msgs, frameBody[2:])
		}
		buf = buf[size:]
	}
	return msgs, append([]byte(nil), buf...), nil
}

func packetTimeBytes(now time.Time) [8]byte {
	s := now.Format("20060102150405")
	cs := min(99, now.Nanosecond()/10_000_000)
	full := fmt.Sprintf("%s%02d", s, cs)
	var out [8]byte
	for i := 0; i < 8; i++ {
		hi := full[i*2] - '0'
		lo := full[i*2+1] - '0'
		out[7-i] = ((hi & 0x0F) << 4) | (lo & 0x0F)
	}
	return out
}

func buildV3Packet(deviceID uint64, command []byte) ([]byte, error) {
	enc, err := aesECBEncryptPKCS7(command)
	if err != nil {
		return nil, err
	}
	totalLen := 40 + len(enc) + 16
	pkt := make([]byte, 0, totalLen)
	pkt = append(pkt, 0x5A, 0x5A, 0x01, 0x11)
	var lb [2]byte
	binary.LittleEndian.PutUint16(lb[:], uint16(totalLen))
	pkt = append(pkt, lb[:]...)
	pkt = append(pkt, 0x20, 0x00, 0x00, 0x00, 0x00, 0x00)
	tb := packetTimeBytes(time.Now().Local())
	pkt = append(pkt, tb[:]...)
	var idb [8]byte
	binary.LittleEndian.PutUint64(idb[:], deviceID)
	pkt = append(pkt, idb[:]...)
	pkt = append(pkt, make([]byte, 12)...)
	pkt = append(pkt, enc...)
	sig := encode32Data(pkt)
	pkt = append(pkt, sig[:]...)
	return pkt, nil
}

func parseMideaTemp(integer, decimal byte) *float64 {
	if integer == 0xFF {
		return nil
	}
	tempInt := (float64(integer) - 50.0) / 2.0
	if decimal == 0 {
		v := roundFloat(tempInt, 2)
		return &v
	}
	base := float64(int(tempInt))
	val := base + float64(decimal)*0.1
	if tempInt < 0 {
		val = base - float64(decimal)*0.1
	}
	v := roundFloat(val, 2)
	return &v
}

func parseBCD(bs []byte) float64 {
	var val int64
	for _, b := range bs {
		val = int64(b>>4)*10 + int64(b&0x0F) + val*100
	}
	return float64(val)
}

func decodeAcPayload(decrypted []byte, attrs map[string]any) {
	if len(decrypted) < 12 || decrypted[0] != 0xAA {
		return
	}
	body := decrypted[10 : len(decrypted)-1]
	if len(body) == 0 {
		return
	}
	bodyType := body[0]
	if bodyType == 0xC0 && len(body) >= 16 {
		power := (body[1] & 0x01) != 0
		mode := int64((body[2] & 0xE0) >> 5)
		target := float64(body[2]&0x0F) + 16.0
		if (body[2] & 0x10) != 0 {
			target += 0.5
		}
		fan := int64(body[3] & 0x7F)
		eco := (body[9] & 0x10) != 0
		aux := (body[9] & 0x08) != 0
		indoor := parseMideaTemp(body[11], body[15]&0x0F)
		outdoor := parseMideaTemp(body[12], body[15]>>4)

		attrs["power"] = power
		attrs["mode"] = mode
		attrs["target_temperature"] = target
		attrs["fan_speed"] = fan
		attrs["eco_mode"] = eco
		attrs["aux_heating"] = aux
		if indoor != nil {
			attrs["indoor_temperature"] = *indoor
		}
		if outdoor != nil {
			attrs["outdoor_temperature"] = *outdoor
		}
	} else if bodyType == 0xC1 && len(body) >= 19 && body[3] == 0x44 {
		sub := body[4:]
		attrs["total_energy_consumption"] = roundFloat(parseBCD(sub[0:4])/100.0, 3)
		attrs["realtime_power"] = roundFloat(parseBCD(sub[12:15])/10.0, 3)
	} else if (bodyType == 0xB0 || bodyType == 0xB1 || bodyType == 0xB5) && len(body) >= 2 {
		propCount := int(body[1])
		cursor := 2
		for i := 0; i < propCount; i++ {
			if cursor+4 > len(body) {
				break
			}
			tag := binary.LittleEndian.Uint16(body[cursor : cursor+2])
			ln := int(body[cursor+3])
			cursor += 4
			if cursor+ln > len(body) {
				break
			}
			val := body[cursor : cursor+ln]
			if tag == 0x0015 && len(val) > 0 && val[0] <= 100 {
				attrs["indoor_humidity"] = val[0]
			}
			cursor += ln
		}
	}
}

func queryAcEndpoint(ctx context.Context, cfg map[string]any, host string, port int) (map[string]any, *AcQueryError) {
	devIDPtr := ParseNumber(cfg["device_id"])
	if devIDPtr == nil {
		return nil, &AcQueryError{Message: "midea_ac.json device_id 无效", ErrorType: "config_error"}
	}
	deviceID := uint64(*devIDPtr)
	tokenHex, _ := cfg["token"].(string)
	keyHex, _ := cfg["key"].(string)
	token, err := hex.DecodeString(strings.TrimSpace(tokenHex))
	if err != nil {
		return nil, &AcQueryError{Message: fmt.Sprintf("token hex 无效: %v", err), ErrorType: "config_error"}
	}
	key, err := hex.DecodeString(strings.TrimSpace(keyHex))
	if err != nil {
		return nil, &AcQueryError{Message: fmt.Sprintf("key hex 无效: %v", err), ErrorType: "config_error"}
	}

	addr := net.JoinHostPort(host, strconv.Itoa(port))
	dialer := net.Dialer{Timeout: 8 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, &AcQueryError{Message: fmt.Sprintf("无法连接空调 %s: %v", addr, err), ErrorType: "ac_connect_failed"}
	}
	defer conn.Close()

	sec := newLocalSecurity()
	hsReq, err := sec.encode8370(token, msgHandshakeReq)
	if err != nil {
		return nil, &AcQueryError{Message: err.Error(), ErrorType: "ac_auth_failed"}
	}
	_ = conn.SetDeadline(time.Now().Add(8 * time.Second))
	if _, err := conn.Write(hsReq); err != nil {
		return nil, &AcQueryError{Message: fmt.Sprintf("握手发送失败: %v", err), ErrorType: "ac_connect_failed"}
	}

	var hdr [8]byte
	if _, err := io.ReadFull(conn, hdr[:]); err != nil {
		return nil, &AcQueryError{Message: fmt.Sprintf("握手响应读取失败: %v", err), ErrorType: "ac_connect_failed"}
	}
	hsLen := int(binary.BigEndian.Uint16(hdr[2:4]))
	if hsLen != 64 || (hdr[5]&0x0F) != msgHandshakeResp {
		return nil, &AcQueryError{Message: fmt.Sprintf("无法连接或鉴权空调 %s", addr), ErrorType: "ac_connect_failed"}
	}
	hsPayload := make([]byte, hsLen)
	if _, err := io.ReadFull(conn, hsPayload); err != nil {
		return nil, &AcQueryError{Message: fmt.Sprintf("握手载荷读取失败: %v", err), ErrorType: "ac_connect_failed"}
	}
	if err := sec.setTCPKey(hsPayload, key); err != nil {
		return nil, &AcQueryError{Message: fmt.Sprintf("空调鉴权失败: %v", err), ErrorType: "ac_connect_failed"}
	}

	for _, qhex := range []string{queryStatusHex, queryNewProtoHex, queryPowerHex} {
		cmd, _ := hex.DecodeString(qhex)
		pkt, err := buildV3Packet(deviceID, cmd)
		if err != nil {
			return nil, &AcQueryError{Message: err.Error(), ErrorType: "ac_error"}
		}
		wire, err := sec.encode8370(pkt, msgEncryptedReq)
		if err != nil {
			return nil, &AcQueryError{Message: err.Error(), ErrorType: "ac_error"}
		}
		_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if _, err := conn.Write(wire); err != nil {
			return nil, &AcQueryError{Message: fmt.Sprintf("发送查询帧失败: %v", err), ErrorType: "ac_error"}
		}
	}

	attrs := map[string]any{}
	var buf []byte
	tmp := make([]byte, 4096)
	deadline := time.Now().Add(3200 * time.Millisecond)

	for time.Now().Before(deadline) {
		_ = conn.SetReadDeadline(time.Now().Add(350 * time.Millisecond))
		n, rerr := conn.Read(tmp)
		if n > 0 {
			buf = append(buf, tmp[:n]...)
			msgs, leftover, derr := sec.decode8370(buf)
			if derr == nil {
				buf = leftover
				for _, m := range msgs {
					if string(m) == "ERROR" || len(m) <= 56 {
						continue
					}
					enc := m[40 : len(m)-16]
					if plain, perr := aesECBDecryptPKCS7(enc); perr == nil {
						decodeAcPayload(plain, attrs)
					}
				}
				if _, ok1 := attrs["indoor_temperature"]; ok1 {
					if _, ok2 := attrs["realtime_power"]; ok2 {
						break
					}
				}
			}
		}
		if rerr != nil {
			if ne, ok := rerr.(net.Error); ok && ne.Timeout() {
				if _, ok1 := attrs["indoor_temperature"]; ok1 {
					if _, ok2 := attrs["realtime_power"]; ok2 {
						break
					}
				}
				continue
			}
			break
		}
	}

	if _, ok1 := attrs["power"]; !ok1 {
		if _, ok2 := attrs["indoor_temperature"]; !ok2 {
			return nil, &AcQueryError{Message: "空调已连接但未返回有效状态报文", ErrorType: "ac_empty_response"}
		}
	}
	return attrs, nil
}

type PersistentTunnel struct {
	mu         sync.Mutex
	cmd        *exec.Cmd
	doneCh     chan struct{}
	target     string
	remoteIP   string
	remotePort int
	localPort  int
}

func NewPersistentTunnel() *PersistentTunnel {
	return &PersistentTunnel{}
}

func (t *PersistentTunnel) Close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.closeLocked()
}

func (t *PersistentTunnel) closeLocked() {
	if t.cmd != nil && t.cmd.Process != nil {
		_ = t.cmd.Process.Kill()
	}
	if t.doneCh != nil {
		select {
		case <-t.doneCh:
		case <-time.After(2 * time.Second):
		}
	}
	t.cmd = nil
	t.doneCh = nil
	t.target = ""
	t.remoteIP = ""
	t.remotePort = 0
	t.localPort = 0
}

func (t *PersistentTunnel) isAliveLocked() bool {
	if t.cmd == nil || t.cmd.Process == nil || t.doneCh == nil {
		return false
	}
	select {
	case <-t.doneCh:
		return false
	default:
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(t.localPort)), 400*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func (t *PersistentTunnel) Ensure(target, remoteIP string, remotePort, connectTimeout int) (string, int, *AcQueryError) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.isAliveLocked() && t.target == target && t.remoteIP == remoteIP && t.remotePort == remotePort && t.localPort > 0 {
		return "127.0.0.1", t.localPort, nil
	}
	t.closeLocked()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", 0, &AcQueryError{Message: fmt.Sprintf("分配本地端口失败: %v", err), ErrorType: "host_offline"}
	}
	localPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	forward := fmt.Sprintf("127.0.0.1:%d:%s:%d", localPort, remoteIP, remotePort)
	args := []string{
		"-o", "BatchMode=yes",
		"-o", "ExitOnForwardFailure=yes",
		"-o", fmt.Sprintf("ConnectTimeout=%d", connectTimeout),
		"-o", "ServerAliveInterval=15",
		"-o", "ServerAliveCountMax=2",
		"-o", "StrictHostKeyChecking=accept-new",
	}
	for _, dir := range []string{"/data/energy/ssh", "./data/energy/ssh"} {
		if fileExists(dir + "/id_ed25519") {
			args = append(args, "-i", dir+"/id_ed25519")
		}
		if fileExists(dir + "/known_hosts") {
			args = append(args, "-o", "UserKnownHostsFile="+dir+"/known_hosts")
		}
		if fileExists(dir + "/id_ed25519") {
			break
		}
	}
	args = append(args, "-N", "-L", forward, target)
	cmd := exec.Command("ssh", args...)
	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf
	if err := cmd.Start(); err != nil {
		return "", 0, &AcQueryError{Message: fmt.Sprintf("启动 ssh 失败: %v", err), ErrorType: "host_offline"}
	}

	doneCh := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(doneCh)
	}()

	deadline := time.Now().Add(time.Duration(connectTimeout+2) * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-doneCh:
			detail := strings.TrimSpace(stderrBuf.String())
			if detail == "" {
				detail = "目标主机离线或拒绝连接"
			}
			return "", 0, &AcQueryError{Message: fmt.Sprintf("SSH 隧道建立失败：%s", detail), ErrorType: "host_offline"}
		default:
		}
		if c, derr := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(localPort)), 200*time.Millisecond); derr == nil {
			_ = c.Close()
			t.cmd = cmd
			t.doneCh = doneCh
			t.target = target
			t.remoteIP = remoteIP
			t.remotePort = remotePort
			t.localPort = localPort
			return "127.0.0.1", localPort, nil
		}
		time.Sleep(120 * time.Millisecond)
	}

	_ = cmd.Process.Kill()
	select {
	case <-doneCh:
	case <-time.After(2 * time.Second):
	}
	return "", 0, &AcQueryError{Message: "SSH 隧道等待绑定本地端口超时（客户端主机可能离线）", ErrorType: "host_offline"}
}

func loadAcConfigMap(acPath string) (map[string]any, *AcQueryError) {
	if !fileExists(acPath) {
		return nil, &AcQueryError{Message: fmt.Sprintf("未找到空调配置文件：%s", acPath), ErrorType: "ac_disabled"}
	}
	raw, err := os.ReadFile(acPath)
	if err != nil {
		return nil, &AcQueryError{Message: fmt.Sprintf("读取 midea_ac.json 失败: %v", err), ErrorType: "config_error"}
	}
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, &AcQueryError{Message: "midea_ac.json 格式无效", ErrorType: "config_error"}
	}
	if en, ok := cfg["enabled"].(bool); ok && !en {
		return nil, &AcQueryError{Message: "空调采样在配置中已禁用", ErrorType: "ac_disabled"}
	}
	for _, k := range []string{"device_id", "ip_address", "token", "key"} {
		if v, exists := cfg[k]; !exists || v == nil || strings.TrimSpace(fmt.Sprintf("%v", v)) == "" {
			return nil, &AcQueryError{Message: fmt.Sprintf("midea_ac.json 缺少必填字段：%s", k), ErrorType: "config_error"}
		}
	}
	return cfg, nil
}

func buildAcReading(cfg map[string]any, resolvedIP string, attrs map[string]any) *AcReading {
	name, _ := cfg["name"].(string)
	if name == "" {
		name = "美的空调"
	}
	var powerOn *bool
	if b, ok := attrs["power"].(bool); ok {
		powerOn = &b
	}
	var modePtr *int64
	if m := ParseNumber(attrs["mode"]); m != nil {
		v := int64(*m)
		modePtr = &v
	}
	var fanPtr *int64
	if f := ParseNumber(attrs["fan_speed"]); f != nil {
		v := int64(*f)
		fanPtr = &v
	}
	var ecoPtr, auxPtr *bool
	if b, ok := attrs["eco_mode"].(bool); ok {
		ecoPtr = &b
	}
	if b, ok := attrs["aux_heating"].(bool); ok {
		auxPtr = &b
	}

	return &AcReading{
		DeviceName:     name,
		IPAddress:      resolvedIP,
		PowerOn:        powerOn,
		Mode:           modePtr,
		ModeName:       acModeName(powerOn, modePtr),
		TargetTemp:     ParseNumber(attrs["target_temperature"]),
		IndoorTemp:     ParseNumber(attrs["indoor_temperature"]),
		OutdoorTemp:    ParseNumber(attrs["outdoor_temperature"]),
		FanSpeed:       fanPtr,
		EcoMode:        ecoPtr,
		AuxHeating:     auxPtr,
		RealtimePowerW: ParseNumber(attrs["realtime_power"]),
		TotalEnergyKwh: ParseNumber(attrs["total_energy_consumption"]),
		RawAttributes:  attrs,
	}
}

func saveUpdatedAcIP(cfg map[string]any, acPath, newIP string) {
	if cur, _ := cfg["ip_address"].(string); cur == newIP {
		return
	}
	cfg["ip_address"] = newIP
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return
	}
	tmp := acPath + ".tmp"
	if os.WriteFile(tmp, append(b, '\n'), 0o600) == nil {
		_ = os.Rename(tmp, acPath)
	}
}

func QueryAcWithTunnel(ctx context.Context, tunnel *PersistentTunnel, acPath string) (*AcReading, *AcQueryError) {
	cfg, qerr := loadAcConfigMap(acPath)
	if qerr != nil {
		return nil, qerr
	}
	port := 6444
	if p := ParseNumber(cfg["port"]); p != nil && int(*p) > 0 {
		port = int(*p)
	}
	var candidates []string
	if ip, _ := cfg["ip_address"].(string); strings.TrimSpace(ip) != "" {
		candidates = append(candidates, strings.TrimSpace(ip))
	}
	if arr, ok := cfg["candidate_ips"].([]any); ok {
		for _, v := range arr {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" && !containsStr(candidates, strings.TrimSpace(s)) {
				candidates = append(candidates, strings.TrimSpace(s))
			}
		}
	}

	transport, _ := cfg["transport"].(map[string]any)
	mode := "direct"
	if m, _ := transport["mode"].(string); strings.TrimSpace(m) != "" {
		mode = strings.ToLower(strings.TrimSpace(m))
	}
	connectTimeout := 8
	if ct := ParseNumber(transport["connect_timeout"]); ct != nil && int(*ct) > 0 {
		connectTimeout = int(*ct)
	}

	if mode == "direct" {
		if tunnel != nil {
			tunnel.Close()
		}
		var lastErr *AcQueryError
		for _, ip := range candidates {
			attrs, err := queryAcEndpoint(ctx, cfg, ip, port)
			if err == nil {
				saveUpdatedAcIP(cfg, acPath, ip)
				return buildAcReading(cfg, ip, attrs), nil
			}
			lastErr = err
		}
		msg := ""
		if lastErr != nil {
			msg = lastErr.Message
		}
		return nil, &AcQueryError{
			Message:   fmt.Sprintf("直连空调失败（尝试了 %s）：%s", strings.Join(candidates, ", "), msg),
			ErrorType: "ac_connect_failed",
		}
	}

	if mode == "ssh_tunnel" {
		if tunnel == nil {
			tunnel = NewPersistentTunnel()
			defer tunnel.Close()
		}
		var targets []string
		if t, _ := transport["ssh_target"].(string); strings.TrimSpace(t) != "" {
			targets = append(targets, strings.TrimSpace(t))
		}
		if arr, ok := transport["fallback_ssh_targets"].([]any); ok {
			for _, v := range arr {
				if s, ok := v.(string); ok && strings.TrimSpace(s) != "" && !containsStr(targets, strings.TrimSpace(s)) {
					targets = append(targets, strings.TrimSpace(s))
				}
			}
		}
		if len(targets) == 0 {
			return nil, &AcQueryError{Message: "ssh_tunnel 模式未配置 ssh_target", ErrorType: "config_error"}
		}

		// Fast path if persistent tunnel already points to a reachable candidate.
		tunnel.mu.Lock()
		prevAlive := tunnel.isAliveLocked()
		prevTarget, prevIP, prevPort := tunnel.target, tunnel.remoteIP, tunnel.remotePort
		tunnel.mu.Unlock()
		if prevAlive && prevPort == port && prevTarget != "" && prevIP != "" {
			if lh, lp, err := tunnel.Ensure(prevTarget, prevIP, port, connectTimeout); err == nil {
				if attrs, qerr := queryAcEndpoint(ctx, cfg, lh, lp); qerr == nil {
					return buildAcReading(cfg, prevIP, attrs), nil
				}
			}
			tunnel.Close()
		}

		var lastErr *AcQueryError
		anySSHUp := false
		for _, target := range targets {
			sshFailed := false
			for _, ip := range candidates {
				lh, lp, terr := tunnel.Ensure(target, ip, port, connectTimeout)
				if terr != nil {
					lastErr = terr
					sshFailed = true
					tunnel.Close()
					break
				}
				anySSHUp = true
				attrs, qerr := queryAcEndpoint(ctx, cfg, lh, lp)
				if qerr == nil {
					saveUpdatedAcIP(cfg, acPath, ip)
					return buildAcReading(cfg, ip, attrs), nil
				}
				lastErr = qerr
				tunnel.Close()
			}
			if !sshFailed && anySSHUp {
				break
			}
		}

		detail := ""
		if lastErr != nil {
			detail = lastErr.Message
		}
		if !anySSHUp {
			return nil, &AcQueryError{
				Message:   fmt.Sprintf("客户端跳板机均不可达（%s）：%s", strings.Join(targets, ", "), detail),
				ErrorType: "host_offline",
			}
		}
		return nil, &AcQueryError{
			Message:   fmt.Sprintf("已连上跳板机，但无法读取空调（尝试了 %s）：%s", strings.Join(candidates, ", "), detail),
			ErrorType: "ac_connect_failed",
		}
	}

	return nil, &AcQueryError{Message: fmt.Sprintf("不支持的 transport.mode: %s", mode), ErrorType: "config_error"}
}

func containsStr(slice []string, item string) bool {
	for _, s := range slice {
		if s == item {
			return true
		}
	}
	return false
}
