package board

import (
	"context"
	"database/sql"
	"encoding/gob"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type sqliteSerializer interface {
	Serialize() ([]byte, error)
	Deserialize([]byte) error
}

const modelWorkerAddrEnv = "KANDER_MODEL_WORKER_ADDR"

var pooledMemDBs = make(chan *sql.DB, 64)

func snapshotModelStore(s *Store) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() {
		return nil, ErrStoreClosed
	}
	conn, err := s.writer.Conn(context.Background())
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	var buf []byte
	err = conn.Raw(func(driverConn any) error {
		var e error
		buf, e = driverConn.(sqliteSerializer).Serialize()
		return e
	})
	return buf, err
}

func acquireMemDB() (*sql.DB, error) {
	select {
	case db := <-pooledMemDBs:
		return db, nil
	default:
	}
	db, err := sql.Open("sqlite", ":memory:?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	return db, nil
}

func releaseMemDB(db *sql.DB) {
	if db == nil {
		return
	}
	select {
	case pooledMemDBs <- db:
	default:
		_ = db.Close()
	}
}

func restoreModelStore(buf []byte) (*Store, error) {
	name := "kander_board_clone_" + strconv.FormatUint(memoryStoreSeq.Add(1), 10)
	db, err := acquireMemDB()
	if err != nil {
		return nil, err
	}
	conn, err := db.Conn(context.Background())
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	err = conn.Raw(func(driverConn any) error {
		return driverConn.(sqliteSerializer).Deserialize(buf)
	})
	closeErr := conn.Close()
	if err != nil || closeErr != nil {
		_ = db.Close()
		return nil, errors.Join(err, closeErr)
	}
	return &Store{writer: db, reader: db, path: ":memory:" + name, memory: true, now: time.Now}, nil
}

func recycleModelStore(s *Store) bool {
	if !s.memory || s.writer != s.reader || !strings.HasPrefix(s.path, ":memory:kander_board_clone_") {
		return false
	}
	s.mu.Lock()
	already := s.closed.Swap(true)
	db := s.writer
	s.mu.Unlock()
	if !already {
		releaseMemDB(db)
	}
	return true
}

type modelWireCursor struct {
	State         string
	Revision      uint64
	DispatchID    string
	Epoch         uint64
	FenceRecordID string
	FenceCycle    string
	FenceLauncher bool
}

type modelWireDebt struct {
	Item   string
	Before []string
}

type modelWireMember struct {
	ID           string
	Label        string
	Launcher     *modelWireCursor
	Original     string
	Executor     bool
	Unproven     bool
	Self         bool
	Stranded     string
	Debts        []modelWireDebt
	Dropped      bool
	OldReclaimed bool
}

type modelWireWorld struct {
	Snap    []byte
	Group   bool
	Members []modelWireMember
	Plans   []string
	Stray   string
	Drops   int
	Seq     int
	Trace   []string
}

type modelWireChild struct {
	Op       string
	Exit     bool
	Finished bool
	HasNar   bool
	Narrow   []string
	Key      string
	World    *modelWireWorld
}

type modelExpandReq struct {
	RunID    int
	World    modelWireWorld
	Focus    string
	HasNar   bool
	Narrow   []string
	Tailed   bool
	TailOnly bool
	NewKnown []string
}

type modelExpandResp struct {
	Children   []modelWireChild
	Violations []string
	Err        string
}

func packModelWorld(w *modelWorld) modelWireWorld {
	out := modelWireWorld{
		Snap:    w.snap,
		Group:   w.group,
		Members: make([]modelWireMember, len(w.members)),
		Plans:   w.plans,
		Stray:   w.stray,
		Drops:   w.drops,
		Seq:     w.seq,
		Trace:   w.trace,
	}
	for i, m := range w.members {
		wm := modelWireMember{
			ID:           m.id,
			Label:        m.label,
			Original:     m.original,
			Executor:     m.executor,
			Unproven:     m.unproven,
			Self:         m.self,
			Stranded:     m.stranded,
			Dropped:      m.dropped,
			OldReclaimed: m.oldReclaimed,
		}
		if m.launcher != nil {
			wm.Launcher = &modelWireCursor{
				State:         m.launcher.state,
				Revision:      m.launcher.revision,
				DispatchID:    m.launcher.auth.DispatchID,
				Epoch:         m.launcher.auth.Epoch,
				FenceRecordID: m.launcher.fence.RecordID,
				FenceCycle:    m.launcher.fence.Cycle,
				FenceLauncher: m.launcher.fence.launcher,
			}
		}
		if len(m.debts) > 0 {
			wm.Debts = make([]modelWireDebt, len(m.debts))
			for j, d := range m.debts {
				wm.Debts[j] = modelWireDebt{Item: d.item, Before: d.before}
			}
		}
		out.Members[i] = wm
	}
	return out
}

func unpackModelWorld(w modelWireWorld, root string) *modelWorld {
	out := &modelWorld{
		root:    root,
		snap:    w.Snap,
		group:   w.Group,
		members: make([]*modelMember, len(w.Members)),
		plans:   w.Plans,
		stray:   w.Stray,
		drops:   w.Drops,
		seq:     w.Seq,
		trace:   w.Trace,
	}
	for i, wm := range w.Members {
		m := &modelMember{
			id:           wm.ID,
			label:        wm.Label,
			original:     wm.Original,
			executor:     wm.Executor,
			unproven:     wm.Unproven,
			self:         wm.Self,
			stranded:     wm.Stranded,
			dropped:      wm.Dropped,
			oldReclaimed: wm.OldReclaimed,
		}
		if wm.Launcher != nil {
			m.launcher = &modelCursor{
				state:    wm.Launcher.State,
				revision: wm.Launcher.Revision,
				auth:     ExecutionAuthorization{DispatchID: wm.Launcher.DispatchID, Epoch: wm.Launcher.Epoch},
				fence:    ExecutionFence{RecordID: wm.Launcher.FenceRecordID, Cycle: wm.Launcher.FenceCycle, launcher: wm.Launcher.FenceLauncher},
			}
		}
		if len(wm.Debts) > 0 {
			m.debts = make([]modelDebt, len(wm.Debts))
			for j, d := range wm.Debts {
				m.debts[j] = modelDebt{item: d.Item, before: d.Before}
			}
		}
		out.members[i] = m
	}
	return out
}

type modelWorkerConn struct {
	conn      net.Conn
	enc       *gob.Encoder
	dec       *gob.Decoder
	seenCount map[int]int
}

type modelWorkerPool struct {
	ln      net.Listener
	workers chan *modelWorkerConn
	conns   []net.Conn
	cmds    []*exec.Cmd
	cancel  context.CancelFunc
}

func startModelWorkerPool(ctx context.Context, count int) (*modelWorkerPool, error) {
	if count < 2 {
		return nil, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	wctx, cancel := context.WithCancel(ctx)
	p := &modelWorkerPool{
		ln:      ln,
		workers: make(chan *modelWorkerConn, count),
		cmds:    make([]*exec.Cmd, 0, count),
		cancel:  cancel,
	}
	addr := ln.Addr().String()
	env := append(os.Environ(), modelWorkerAddrEnv+"="+addr)
	for range count {
		cmd := exec.CommandContext(wctx, exe, "-test.run=^TestModelWorkerProcess$", "-test.timeout=0")
		cmd.Env = env
		if err := cmd.Start(); err != nil {
			p.close()
			return nil, err
		}
		p.cmds = append(p.cmds, cmd)
	}
	type acceptRes struct {
		c   net.Conn
		err error
	}
	ch := make(chan acceptRes, count)
	go func() {
		for range count {
			c, err := ln.Accept()
			ch <- acceptRes{c, err}
			if err != nil {
				return
			}
		}
	}()
	timer := time.NewTimer(30 * time.Second)
	defer timer.Stop()
	for range count {
		select {
		case res := <-ch:
			if res.err != nil {
				p.close()
				return nil, res.err
			}
			p.conns = append(p.conns, res.c)
			p.workers <- &modelWorkerConn{conn: res.c, enc: gob.NewEncoder(res.c), dec: gob.NewDecoder(res.c), seenCount: map[int]int{}}
		case <-timer.C:
			p.close()
			return nil, errors.New("timed out waiting for model worker processes")
		case <-ctx.Done():
			p.close()
			return nil, ctx.Err()
		}
	}
	return p, nil
}

func (p *modelWorkerPool) close() {
	if p == nil {
		return
	}
	for _, c := range p.conns {
		_ = c.Close()
	}
	_ = p.ln.Close()
	p.cancel()
	for _, cmd := range p.cmds {
		_ = cmd.Wait()
	}
}

func (p *modelWorkerPool) expand(req modelExpandReq, knownList []string) (modelExpandResp, error) {
	w := <-p.workers
	defer func() { p.workers <- w }()
	prev := w.seenCount[req.RunID]
	if prev < len(knownList) {
		req.NewKnown = knownList[prev:]
	}
	if err := w.enc.Encode(req); err != nil {
		return modelExpandResp{}, err
	}
	var resp modelExpandResp
	if err := w.dec.Decode(&resp); err != nil {
		return modelExpandResp{}, err
	}
	w.seenCount[req.RunID] = len(knownList)
	return resp, nil
}

func modelWorkerCount() int {
	n := runtime.GOMAXPROCS(0)
	if n > 28 {
		n = 28
	}
	if n > 4 {
		n -= 2
	}
	return n
}

func (p *modelWorkerPool) expandBatch(s *modelSearch, ids []int, tailOnly bool) []modelExpansion {
	knownList := make([]string, len(s.nodes))
	for i, n := range s.nodes {
		knownList[i] = n.key
	}
	results := make([]modelExpansion, len(ids))
	var wg sync.WaitGroup
	work := make(chan int, len(ids))
	for at := range ids {
		work <- at
	}
	close(work)
	workers := min(cap(p.workers), len(ids))
	for range workers {
		wg.Go(func() {
			for at := range work {
				n := s.nodes[ids[at]]
				req := modelExpandReq{
					RunID:    s.runID,
					World:    packModelWorld(n.world),
					Focus:    n.focus,
					HasNar:   n.narrow != nil,
					Narrow:   n.narrow,
					Tailed:   n.tailed,
					TailOnly: tailOnly,
				}
				resp, err := p.expand(req, knownList)
				if err != nil {
					results[at] = modelExpansion{err: modelInfra(err)}
					continue
				}
				var x modelExpansion
				if resp.Err != "" {
					x.err = errors.New(resp.Err)
				}
				x.violations = resp.Violations
				x.children = make([]modelChild, len(resp.Children))
				for i, wc := range resp.Children {
					var nar []string
					if wc.HasNar {
						nar = wc.Narrow
						if nar == nil {
							nar = []string{}
						}
					}
					mc := modelChild{
						op:       wc.Op,
						exit:     wc.Exit,
						finished: wc.Finished,
						narrow:   nar,
						key:      wc.Key,
					}
					if wc.World != nil {
						mc.world = unpackModelWorld(*wc.World, s.worldRoot())
					}
					x.children[i] = mc
				}
				results[at] = x
			}
		})
	}
	wg.Wait()
	return results
}

func TestModelWorkerProcess(t *testing.T) {
	t.Parallel()
	addr := os.Getenv(modelWorkerAddrEnv)
	if addr == "" {
		t.Skip("model worker helper")
	}
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	dec := gob.NewDecoder(conn)
	enc := gob.NewEncoder(conn)
	ops := modelOps()
	scratch := fmt.Sprintf("w-%d", os.Getpid())
	knownByRun := map[int]map[string]int{}
	for {
		var req modelExpandReq
		if err := dec.Decode(&req); err != nil {
			return
		}
		idx := knownByRun[req.RunID]
		if idx == nil {
			idx = map[string]int{}
			knownByRun[req.RunID] = idx
		}
		for _, k := range req.NewKnown {
			idx[k] = len(idx)
		}
		resp := runModelWorkerRequest(ops, scratch, idx, req)
		if err := enc.Encode(resp); err != nil {
			return
		}
	}
}

func runModelWorkerRequest(ops []modelOp, scratch string, idx map[string]int, req modelExpandReq) modelExpandResp {
	s := &modelSearch{ops: ops, index: idx, scratch: scratch}
	w := unpackModelWorld(req.World, s.worldRoot())
	c, err := w.clone(s.worldRoot())
	if err != nil {
		return modelExpandResp{Err: err.Error()}
	}
	facts, err := c.read()
	closeTestStoreForRoot(c.root)
	if err != nil {
		return modelExpandResp{Err: err.Error()}
	}
	facts.world = w
	var nar []string
	if req.HasNar {
		nar = slices.Clone(req.Narrow)
		if nar == nil {
			nar = []string{}
		}
	}
	n := &modelNode{world: w, facts: facts, focus: req.Focus, narrow: nar, tailed: req.Tailed}
	x := s.expand(n, req.TailOnly)
	resp := modelExpandResp{Violations: x.violations}
	if x.err != nil {
		resp.Err = x.err.Error()
		return resp
	}
	resp.Children = make([]modelWireChild, len(x.children))
	for i, mc := range x.children {
		wc := modelWireChild{
			Op:       mc.op,
			Exit:     mc.exit,
			Finished: mc.finished,
			HasNar:   mc.narrow != nil,
			Narrow:   mc.narrow,
			Key:      mc.key,
		}
		if mc.world != nil {
			pw := packModelWorld(mc.world)
			wc.World = &pw
		}
		resp.Children[i] = wc
	}
	return resp
}
