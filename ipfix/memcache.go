//: ----------------------------------------------------------------------------
//: Copyright (C) 2017 Verizon.  All Rights Reserved.
//: All Rights Reserved
//:
//: file:    memcache.go
//: details: handles template caching in memory with sharding feature
//: author:  Mehrdad Arshad Rad
//: date:    02/01/2017
//:
//: Licensed under the Apache License, Version 2.0 (the "License");
//: you may not use this file except in compliance with the License.
//: You may obtain a copy of the License at
//:
//:     http://www.apache.org/licenses/LICENSE-2.0
//:
//: Unless required by applicable law or agreed to in writing, software
//: distributed under the License is distributed on an "AS IS" BASIS,
//: WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//: See the License for the specific language governing permissions and
//: limitations under the License.
//: ----------------------------------------------------------------------------

package ipfix

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"hash/fnv"
	"io/ioutil"
	"net"
	"sort"
	"sync"
	"time"

	"github.com/EdgeCast/vflow/log"
)

var shardNo = 32

// MemCache represents templates shards
type MemCache []*TemplatesShard

// Data represents template records and
// updated timestamp
type Data struct {
	Template  TemplateRecord
	Timestamp int64
}

// TemplatesShard represents a shard
type TemplatesShard struct {
	Templates map[uint32]Data
	sync.RWMutex
}
type memCacheDisk struct {
	Cache   MemCache
	ShardNo int
}

// GetCache tries to load saved templates
// otherwise it constructs new empty shards
func GetCache(cacheFile string) MemCache {
	var (
		mem memCacheDisk
		err error
	)

	b, err := ioutil.ReadFile(cacheFile)
	if err == nil {
		err = json.Unmarshal(b, &mem)
		if err == nil && mem.ShardNo == shardNo {
			return mem.Cache
		}
	}

	m := make(MemCache, shardNo)
	for i := 0; i < shardNo; i++ {
		m[i] = &TemplatesShard{Templates: make(map[uint32]Data)}
	}

	return m
}

func (m MemCache) getShard(id uint16, addr net.IP, port uint16, srcID uint32) (*TemplatesShard, uint32) {
	bSrcID := make([]byte, 4)
	btemplateID := make([]byte, 2)
	bPort := make([]byte, 2)
	binary.BigEndian.PutUint32(bSrcID, srcID)
	binary.BigEndian.PutUint16(btemplateID, id)
	binary.BigEndian.PutUint16(bPort, port)

	var key []byte
	key = append(key, addr...)
	key = append(key, bSrcID...)
	key = append(key, btemplateID...)
	key = append(key, bPort...)

	hash := fnv.New32()
	hash.Write(key)
	hSum32 := hash.Sum32()
	return m[uint(hSum32)%uint(shardNo)], hSum32
}

// Insert inserts an external IPFIX template manually.
func (m MemCache) Insert(id uint16, addr net.IP, srcPort uint16, tr TemplateRecord, srcID uint32) {
	shard, key := m.getShard(id, addr, srcPort, srcID)
	shard.Lock()
	defer shard.Unlock()
	shard.Templates[key] = Data{tr, time.Now().Unix()}
}

// Retrieve returns the IPFIX template record for given parameters.
func (m MemCache) Retrieve(id uint16, addr net.IP, srcPort uint16, srcID uint32) (TemplateRecord, bool) {
	shard, key := m.getShard(id, addr, srcPort, srcID)
	shard.RLock()
	defer shard.RUnlock()
	v, ok := shard.Templates[key]

	return v.Template, ok
}

// Fill a slice with all known set ids. This is inefficient and is only used for error reporting or debugging.
func (m MemCache) allSetIds() []int {
	num := 0
	for _, shard := range m {
		num += len(shard.Templates)
	}
	result := make([]int, 0, num)
	for _, shard := range m {
		shard.RLock()
		for _, set := range shard.Templates {
			result = append(result, int(set.Template.TemplateID))
		}
		shard.RUnlock()
	}
	sort.Ints(result)
	return result
}

// Dump saves the current templates to hard disk
func (m MemCache) Dump(cacheFile string) error {
	b, err := json.Marshal(
		memCacheDisk{
			m,
			shardNo,
		},
	)
	if err != nil {
		return err
	}

	err = ioutil.WriteFile(cacheFile, b, 0o644)
	if err != nil {
		return err
	}

	return nil
}

// InvalidateTemplateCache start periodic check to delete expired template
// based on specified expiration in seconds and dump the cache to file after
// deletion if a dump file is provided. It should be call in a goroutine.
func (m MemCache) InvalidateTemplateCache(ctx context.Context, interval, expiration int64, dump string) {
	if interval < 1 {
		interval = 1
	}
	ticker := time.NewTicker(time.Duration(interval) * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			count := 0
			for _, shard := range m {
				count += shard.removeExpiredTemplate(expiration)
			}
			log.Logger.Printf("ipfix memCache clean up %d templates", count)
			if dump != "" {
				err := m.Dump(dump)
				if err != nil {
					log.Logger.Printf("Error in dumping memCache to file, %v", err)
				}
			}
		}
	}
}

func (t *TemplatesShard) removeExpiredTemplate(expiration int64) int {
	t.Lock()
	defer t.Unlock()
	count := 0
	for key, template := range t.Templates {
		if time.Now().Unix()-template.Timestamp > expiration {
			delete(t.Templates, key)
			count += 1
		}
	}
	return count
}
