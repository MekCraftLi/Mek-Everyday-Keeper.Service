package camera

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"net"
	"strings"
	"time"
)

const (
	rpcMagic0 = 'B'
	rpcMagic1 = 'K'
	rpcVer    = 1

	rpcTypeReq   = 0
	rpcTypeResp  = 1
	rpcTypeEvent = 2
	rpcTypeChunk = 3

	rpcFlagAuth      = 0x04
	rpcFlagDangerous = 0x08

	rpcHeaderSize  = 16
	rpcAuthTagSize = 16
	rpcCRCSize     = 4
	rpcMaxPayload  = 1024

	CmdPing           uint16 = 0x0001
	CmdSysInfo        uint16 = 0x0002
	CmdGetNonce       uint16 = 0x0101
	CmdAuthLogin      uint16 = 0x0102
	CmdGpioGet        uint16 = 0x0301
	CmdGpioSet        uint16 = 0x0302
	CmdAdcRead        uint16 = 0x0303
	CmdCamInfo        uint16 = 0x0401
	CmdCamCapture     uint16 = 0x0402
	CmdCamBusReset    uint16 = 0x0404
	CmdCamStreamStart uint16 = 0x0407
	CmdCamStreamStop  uint16 = 0x0408

	EvtTransferDone uint16 = 0x8010
)

type rpcFrame struct {
	Type    uint8
	Cmd     uint16
	Status  uint16
	Seq     uint32
	Payload []byte
}

func encodeFrame(ftype uint8, cmd uint16, seq uint32, payload []byte, dangerous bool, authKey []byte, nonce uint32) []byte {
	flags := ftype & 0x03
	if dangerous {
		flags |= rpcFlagDangerous
	}
	if len(authKey) > 0 {
		flags |= rpcFlagAuth
	}
	bodyLen := rpcHeaderSize + len(payload)
	if len(authKey) > 0 {
		bodyLen += rpcAuthTagSize
	}
	buf := make([]byte, bodyLen+rpcCRCSize)
	buf[0] = rpcMagic0
	buf[1] = rpcMagic1
	buf[2] = rpcVer
	buf[3] = flags
	binary.LittleEndian.PutUint16(buf[4:6], cmd)
	binary.LittleEndian.PutUint16(buf[6:8], 0)
	binary.LittleEndian.PutUint32(buf[8:12], seq)
	binary.LittleEndian.PutUint16(buf[12:14], uint16(len(payload)))
	binary.LittleEndian.PutUint16(buf[14:16], 0)
	copy(buf[16:16+len(payload)], payload)

	bodyEnd := 16 + len(payload)
	if len(authKey) > 0 {
		mac := hmac.New(sha256.New, authKey)
		var nb [4]byte
		binary.LittleEndian.PutUint32(nb[:], nonce)
		_, _ = mac.Write(nb[:])
		_, _ = mac.Write(buf[:bodyEnd])
		sum := mac.Sum(nil)
		copy(buf[bodyEnd:bodyEnd+rpcAuthTagSize], sum[:rpcAuthTagSize])
		bodyEnd += rpcAuthTagSize
	}
	crc := crc32.ChecksumIEEE(buf[:bodyEnd])
	binary.LittleEndian.PutUint32(buf[bodyEnd:bodyEnd+rpcCRCSize], crc)
	return buf
}

type streamDecoder struct {
	buf []byte
}

func (d *streamDecoder) feed(data []byte) []rpcFrame {
	if len(data) > 0 {
		d.buf = append(d.buf, data...)
	}
	var out []rpcFrame
	for len(d.buf) >= 2 {
		idx := bytes.Index(d.buf, []byte{rpcMagic0, rpcMagic1})
		if idx < 0 {
			d.buf = d.buf[len(d.buf)-1:]
			return out
		}
		if idx > 0 {
			d.buf = d.buf[idx:]
		}
		if len(d.buf) < rpcHeaderSize {
			return out
		}
		ver := d.buf[2]
		flags := d.buf[3]
		cmd := binary.LittleEndian.Uint16(d.buf[4:6])
		status := binary.LittleEndian.Uint16(d.buf[6:8])
		seq := binary.LittleEndian.Uint32(d.buf[8:12])
		plen := int(binary.LittleEndian.Uint16(d.buf[12:14]))
		res := binary.LittleEndian.Uint16(d.buf[14:16])
		if ver != rpcVer || res != 0 || plen > rpcMaxPayload {
			d.buf = d.buf[1:]
			continue
		}
		authLen := 0
		if (flags & rpcFlagAuth) != 0 {
			authLen = rpcAuthTagSize
		}
		total := rpcHeaderSize + plen + authLen + rpcCRCSize
		if len(d.buf) < total {
			return out
		}
		raw := d.buf[:total]
		expCRC := binary.LittleEndian.Uint32(raw[total-4:])
		actCRC := crc32.ChecksumIEEE(raw[:total-4])
		if actCRC != expCRC {
			d.buf = d.buf[1:]
			continue
		}
		pl := make([]byte, plen)
		copy(pl, raw[rpcHeaderSize:rpcHeaderSize+plen])
		out = append(out, rpcFrame{
			Type:    flags & 0x03,
			Cmd:     cmd,
			Status:  status,
			Seq:     seq,
			Payload: pl,
		})
		d.buf = d.buf[total:]
	}
	return out
}

type SysInfo struct {
	FirmwareVer  string `json:"firmware_ver"`
	UptimeMs     uint32 `json:"uptime_ms"`
	ResetReason  string `json:"reset_reason"`
	FailCount    uint16 `json:"fail_cnt"`
	SafeMode     uint8  `json:"safe_mode"`
	OtaState     uint8  `json:"ota_state"`
	WifiMode     string `json:"wifi_mode"`
	Connected    uint8  `json:"connected"`
	RSSI         int    `json:"rssi"`
	AuthRequired uint8  `json:"auth_required"`
	IP           string `json:"ip"`
	MACRedacted  string `json:"mac_redacted"`
	Port         uint16 `json:"port"`
	SafeFlags    string `json:"safe_flags"`
	FreeHeap     uint32 `json:"free_heap"`
	OtaDLSize    uint32 `json:"ota_dl_size"`
}

func parseSysInfo(pl []byte) (*SysInfo, error) {
	if len(pl) < 76 {
		return nil, fmt.Errorf("sys_info payload too short: %d", len(pl))
	}
	verBytes := pl[0:24]
	if i := bytes.IndexByte(verBytes, 0); i >= 0 {
		verBytes = verBytes[:i]
	}
	uptime := binary.LittleEndian.Uint32(pl[24:28])
	resetReason := binary.LittleEndian.Uint32(pl[28:32])
	failCnt := binary.LittleEndian.Uint16(pl[32:34])
	safeMode := pl[34]
	otaState := pl[35]
	wmode := pl[36]
	wconn := pl[37]
	rssiU := pl[38]
	authReq := pl[39]
	rssi := int(rssiU)
	if rssi >= 128 {
		rssi -= 256
	}
	ipBytes := pl[40:56]
	if i := bytes.IndexByte(ipBytes, 0); i >= 0 {
		ipBytes = ipBytes[:i]
	}
	macSuffix := fmt.Sprintf("%02x:%02x", pl[60], pl[61])
	port := binary.LittleEndian.Uint16(pl[62:64])
	safeFlags := binary.LittleEndian.Uint32(pl[64:68])
	freeHeap := binary.LittleEndian.Uint32(pl[68:72])
	dlSize := binary.LittleEndian.Uint32(pl[72:76])

	wifiModeStr := fmt.Sprintf("%d", wmode)
	switch wmode {
	case 0:
		wifiModeStr = "IDLE"
	case 1:
		wifiModeStr = "STA"
	case 2:
		wifiModeStr = "SOFTAP"
	}

	return &SysInfo{
		FirmwareVer:  string(verBytes),
		UptimeMs:     uptime,
		ResetReason:  fmt.Sprintf("0x%08x", resetReason),
		FailCount:    failCnt,
		SafeMode:     safeMode,
		OtaState:     otaState,
		WifiMode:     wifiModeStr,
		Connected:    wconn,
		RSSI:         rssi,
		AuthRequired: authReq,
		IP:           string(ipBytes),
		MACRedacted:  "**:**:**:**:" + macSuffix,
		Port:         port,
		SafeFlags:    fmt.Sprintf("0x%x", safeFlags),
		FreeHeap:     freeHeap,
		OtaDLSize:    dlSize,
	}, nil
}

type CamInfo struct {
	ChipID   string `json:"chip_id"`
	I2CAddr  string `json:"i2c_addr"`
	Detected bool   `json:"detected"`
	Width    uint16 `json:"width"`
	Height   uint16 `json:"height"`
	Format   uint8  `json:"format"`
	MaxBytes uint32 `json:"max_bytes"`
}

func parseCamInfo(pl []byte) (*CamInfo, error) {
	if len(pl) < 16 {
		return nil, fmt.Errorf("cam_info payload too short: %d", len(pl))
	}
	chip := binary.LittleEndian.Uint16(pl[0:2])
	addr := pl[2]
	det := pl[3] != 0
	w := binary.LittleEndian.Uint16(pl[4:6])
	h := binary.LittleEndian.Uint16(pl[6:8])
	fmtCode := pl[8]
	maxB := binary.LittleEndian.Uint32(pl[12:16])
	return &CamInfo{
		ChipID:   fmt.Sprintf("0x%04x", chip),
		I2CAddr:  fmt.Sprintf("0x%02x", addr),
		Detected: det,
		Width:    w,
		Height:   h,
		Format:   fmtCode,
		MaxBytes: maxB,
	}, nil
}

type AdcReading struct {
	Channel uint8  `json:"channel"`
	Raw     uint16 `json:"raw"`
	MV      uint16 `json:"mv"`
	Valid   bool   `json:"valid"`
}

type CaptureResult struct {
	JPEG      []byte
	Width     int
	Height    int
	Format    uint32
	CRCOK     bool
	Duration  time.Duration
	SessionID uint32
}

type RPCClient struct {
	conn    net.Conn
	dec     streamDecoder
	seq     uint32
	authKey []byte
	nonce   uint32
}

func DialRPC(ctx context.Context, addr string, timeout time.Duration, authKeyHex string) (*RPCClient, error) {
	if timeout <= 0 {
		timeout = 8 * time.Second
	}
	var key []byte
	if kh := strings.TrimSpace(authKeyHex); kh != "" {
		b, err := hex.DecodeString(kh)
		if err != nil {
			return nil, fmt.Errorf("invalid auth_key_hex: %w", err)
		}
		key = b
	}
	dialer := net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
	}
	c := &RPCClient{
		conn:    conn,
		seq:     1,
		authKey: key,
	}
	if len(key) > 0 {
		if err := c.authHandshake(ctx, timeout); err != nil {
			_ = conn.Close()
			return nil, err
		}
	}
	return c, nil
}

func (c *RPCClient) Close() error {
	if c.conn != nil {
		return c.conn.Close()
	}
	return nil
}

func (c *RPCClient) call(ctx context.Context, cmd uint16, payload []byte, timeout time.Duration, wantChunks bool) (uint16, []byte, []byte, []byte, error) {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	seq := c.seq
	c.seq++
	pkt := encodeFrame(rpcTypeReq, cmd, seq, payload, false, c.authKey, c.nonce)

	deadline := time.Now().Add(timeout)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	_ = c.conn.SetWriteDeadline(deadline)
	if _, err := c.conn.Write(pkt); err != nil {
		return 0, nil, nil, nil, fmt.Errorf("rpc write 0x%04x: %w", cmd, err)
	}

	var respStatus uint16
	var respPayload []byte
	var gotResp bool
	var chunks []byte
	var doneEvt []byte
	buf := make([]byte, 2048)

	for time.Now().Before(deadline) {
		if err := ctx.Err(); err != nil {
			return 0, nil, nil, nil, err
		}
		readUntil := time.Now().Add(300 * time.Millisecond)
		if deadline.Before(readUntil) {
			readUntil = deadline
		}
		_ = c.conn.SetReadDeadline(readUntil)
		n, err := c.conn.Read(buf)
		if n > 0 {
			for _, f := range c.dec.feed(buf[:n]) {
				switch f.Type {
				case rpcTypeEvent:
					if f.Cmd == EvtTransferDone {
						doneEvt = f.Payload
					}
				case rpcTypeChunk:
					if f.Seq == seq && len(f.Payload) >= 16 {
						clen := int(binary.LittleEndian.Uint16(f.Payload[12:14]))
						if 16+clen <= len(f.Payload) {
							chunks = append(chunks, f.Payload[16:16+clen]...)
						}
					}
				case rpcTypeResp:
					if f.Cmd == cmd && f.Seq == seq {
						respStatus = f.Status
						respPayload = f.Payload
						gotResp = true
						if !wantChunks || respStatus != 0 {
							return respStatus, respPayload, chunks, doneEvt, nil
						}
					}
				}
			}
			if wantChunks && gotResp && doneEvt != nil {
				return respStatus, respPayload, chunks, doneEvt, nil
			}
		}
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			if errors.Is(err, io.EOF) {
				if wantChunks && gotResp && len(chunks) > 0 {
					return respStatus, respPayload, chunks, doneEvt, nil
				}
				return 0, nil, nil, nil, io.EOF
			}
			return 0, nil, nil, nil, err
		}
	}
	if wantChunks && gotResp {
		return respStatus, respPayload, chunks, doneEvt, nil
	}
	return 0, nil, nil, nil, fmt.Errorf("rpc timeout waiting for cmd 0x%04x", cmd)
}

func (c *RPCClient) authHandshake(ctx context.Context, timeout time.Duration) error {
	st, pl, _, _, err := c.call(ctx, CmdGetNonce, nil, timeout, false)
	if err != nil {
		return err
	}
	if st != 0 || len(pl) != 4 {
		return fmt.Errorf("GET_NONCE failed: status=0x%04x len=%d", st, len(pl))
	}
	c.nonce = binary.LittleEndian.Uint32(pl)
	st, _, _, _, err = c.call(ctx, CmdAuthLogin, nil, timeout, false)
	if err != nil {
		return err
	}
	if st != 0 {
		return fmt.Errorf("AUTH_LOGIN failed: status=0x%04x", st)
	}
	return nil
}

func (c *RPCClient) SysInfo(ctx context.Context, timeout time.Duration) (*SysInfo, error) {
	st, pl, _, _, err := c.call(ctx, CmdSysInfo, nil, timeout, false)
	if err != nil {
		return nil, err
	}
	if st != 0 {
		return nil, fmt.Errorf("SYS_INFO failed: status=0x%04x", st)
	}
	return parseSysInfo(pl)
}

func (c *RPCClient) CamInfo(ctx context.Context, timeout time.Duration) (*CamInfo, error) {
	st, pl, _, _, err := c.call(ctx, CmdCamInfo, nil, timeout, false)
	if err != nil {
		return nil, err
	}
	if st != 0 {
		return nil, fmt.Errorf("CAM_INFO failed: status=0x%04x", st)
	}
	return parseCamInfo(pl)
}

func (c *RPCClient) GpioGet(ctx context.Context, pin uint8, timeout time.Duration) (uint8, error) {
	st, pl, _, _, err := c.call(ctx, CmdGpioGet, []byte{pin}, timeout, false)
	if err != nil {
		return 0, err
	}
	if st != 0 || len(pl) < 2 {
		return 0, fmt.Errorf("GPIO_GET(%d) failed: status=0x%04x len=%d", pin, st, len(pl))
	}
	return pl[1], nil
}

func (c *RPCClient) GpioSet(ctx context.Context, pin, level uint8, timeout time.Duration) error {
	st, _, _, _, err := c.call(ctx, CmdGpioSet, []byte{pin, level}, timeout, false)
	if err != nil {
		return err
	}
	if st != 0 {
		return fmt.Errorf("GPIO_SET(%d,%d) failed: status=0x%04x", pin, level, st)
	}
	return nil
}

func (c *RPCClient) AdcRead(ctx context.Context, ch *uint8, timeout time.Duration) (*AdcReading, error) {
	var plReq []byte
	if ch != nil {
		plReq = []byte{*ch}
	}
	st, pl, _, _, err := c.call(ctx, CmdAdcRead, plReq, timeout, false)
	if err != nil {
		return nil, err
	}
	if st != 0 || len(pl) < 8 {
		return nil, fmt.Errorf("ADC_READ failed: status=0x%04x len=%d", st, len(pl))
	}
	return &AdcReading{
		MV:      binary.LittleEndian.Uint16(pl[0:2]),
		Raw:     binary.LittleEndian.Uint16(pl[2:4]),
		Channel: pl[4],
		Valid:   pl[5] != 0,
	}, nil
}

func (c *RPCClient) CamCapture(ctx context.Context, timeout time.Duration) (*CaptureResult, error) {
	t0 := time.Now()
	st, pl, data, evt, err := c.call(ctx, CmdCamCapture, nil, timeout, true)
	if err != nil {
		return nil, err
	}
	if st != 0 {
		return nil, fmt.Errorf("CAM_CAPTURE failed: status=0x%04x", st)
	}
	if len(pl) < 28 {
		return nil, fmt.Errorf("CAM_CAPTURE short response: %d bytes", len(pl))
	}
	sid := binary.LittleEndian.Uint32(pl[0:4])
	expSize := binary.LittleEndian.Uint32(pl[4:8])
	w := int(binary.LittleEndian.Uint32(pl[8:12]))
	h := int(binary.LittleEndian.Uint32(pl[12:16]))
	fmtCode := binary.LittleEndian.Uint32(pl[16:20])
	expCRC := binary.LittleEndian.Uint32(pl[24:28])

	crcOK := false
	if len(evt) >= 12 {
		evtTot := binary.LittleEndian.Uint32(evt[4:8])
		evtCRC := binary.LittleEndian.Uint32(evt[8:12])
		actCRC := crc32.ChecksumIEEE(data)
		crcOK = uint32(len(data)) == evtTot && actCRC == evtCRC
	} else if len(data) > 0 && uint32(len(data)) == expSize {
		crcOK = crc32.ChecksumIEEE(data) == expCRC
	}
	if len(data) < 2 || data[0] != 0xFF || data[1] != 0xD8 {
		return nil, fmt.Errorf("CAM_CAPTURE returned non-JPEG payload (%d B)", len(data))
	}
	return &CaptureResult{
		JPEG:      data,
		Width:     w,
		Height:    h,
		Format:    fmtCode,
		CRCOK:     crcOK,
		Duration:  time.Since(t0),
		SessionID: sid,
	}, nil
}

func (c *RPCClient) CamStreamStart(ctx context.Context, intervalMs, ttlSec uint16, timeout time.Duration) (uint32, uint16, error) {
	var req [4]byte
	binary.LittleEndian.PutUint16(req[0:2], intervalMs)
	binary.LittleEndian.PutUint16(req[2:4], ttlSec)
	st, pl, _, _, err := c.call(ctx, CmdCamStreamStart, req[:], timeout, false)
	if err != nil {
		return 0, 0, err
	}
	if st != 0 || len(pl) < 6 {
		return 0, 0, fmt.Errorf("CAM_STREAM_START failed: status=0x%04x len=%d", st, len(pl))
	}
	sid := binary.LittleEndian.Uint32(pl[0:4])
	port := binary.LittleEndian.Uint16(pl[4:6])
	return sid, port, nil
}

func (c *RPCClient) CamStreamStop(ctx context.Context, timeout time.Duration) error {
	st, _, _, _, err := c.call(ctx, CmdCamStreamStop, nil, timeout, false)
	if err != nil {
		return err
	}
	if st != 0 {
		return fmt.Errorf("CAM_STREAM_STOP failed: status=0x%04x", st)
	}
	return nil
}
