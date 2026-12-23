# TODO List

> 🌐 [中文](TODO_List.md) | **English**

v0.1.1
1. Basic directory structure
2. HTTP startup

---

v0.1.2
1. Theme creation, viewing
2. Doc write, query

---

v0.1.3
1. Invert docs into an inverted index

---

v0.1.4
1. Initial search features, query, aggregation

---

v0.1.5
1. Add index info files
2. Index storage sharded  --> the divide-and-conquer idea already handles sorting and pagination

--- 

v0.1.6
1. Write a large number of docs to test, write 50k docs to test
2. Optimize code

```shell
Test results:

Write:  49234 docs, inverted index on title and author

Inverted-index size: 13M   66554 index files

Query  id only
10 runs average : 0.9ms
100 runs average :  1.6ms
10 page turns average :  0.3ms


Query  all data
10 runs average :  7.6ms
100 runs average :  14.2ms
10 page turns average :  4.7ms

```

---

v0.1.7
1. Filter particles, modal particles, adjectives
2. Store docs' doc, shard docId storage by hash
3. Add a total doc count to the theme info
4. Compute and record a sumMd5 per doc to prevent duplicate submissions

---

v0.1.8
1. Store the terms corresponding to each docId
2. Add doc cache  
3. Optimize search
4. Add search term cache 

---

[TODO] v0.1.9
1. Write a large number of docs to test, write 500k docs to test
2. Optimize code
3. Stress test
```shell
Test results:

Write: 

Inverted-index size:   

Query  id only
10 runs average :
100 runs average :
10 page turns average :


Query  all data
10 runs average :  7.6ms
100 runs average :  14.2ms
10 page turns average :  4.7ms

Stress:
10000 requests, 100 concurrent
Average time: 83.0771102262ms
Max time: 601.546476ms
Min time: 1.34796ms

10000 requests, 1000 concurrent

100000 requests, 10000 concurrent

```


[TODO List]
- term prefix trie --> search term matching
- term filtering
- term dictionary, stored and identified by term id
- Prefix-trie filtering and matching of search terms --> avoid wasting time querying terms that have no index
- Delete
- Add custom index
- Update (delete then insert): value update, doc content update
- API specification
- Total count stats
- Reverse-order query
- Research distributed storage (p2p direction)
- Admin console (web) design
- Authentication
- Search term stats, search stats --> hot terms feature
- Rate limiting
- Cluster


---

[Limitations]
- Text search only
- Slow writes, fast reads
- Trade space for time
- Only the match positions of the nearest matching terms are highlighted; full-text highlight is not supported (more highlight means more storage and more time, so this feature is dropped to make queries faster and save physical resources)

[Future]
- Image search
- Autocomplete search

---

v1.0.6 (2026-12-23, completed)
1. Tag aggregation endpoints: `GET /tags/top` (site-wide Top-N), `GET /facets` (facet / grouped statistics)
2. Metric definition fixed: `count` = number of live documents containing that value; ties sorted by value asc
3. Keyword field constraints, fast posting path + full scan, result cache (invalidated on write)
