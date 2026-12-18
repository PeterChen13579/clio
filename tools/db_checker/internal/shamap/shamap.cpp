#include "shamap/SHAMap.hpp"

#include "shamap/SHAMapItem.hpp"
#include "shamap/SHAMapTreeNode.hpp"

#include <shamap.h>
#include <xrpl/basics/Slice.h>
#include <xrpl/basics/base_uint.h>
#include <xrpl/protocol/STTx.h>
#include <xrpl/protocol/Serializer.h>

#include <cstring>
#include <iostream>

struct SHAMapWrapper {
    ripple::SHAMap map;

    SHAMapWrapper(ripple::SHAMapType t) : map{t}
    {
    }
};

SHAMap
SHAMapStateInit()
{
    auto ret = new SHAMapWrapper{ripple::SHAMapType::STATE};
    return (SHAMap)ret;
}

SHAMap
SHAMapTxMetaInit()
{
    auto ret = new SHAMapWrapper{ripple::SHAMapType::TRANSACTION};
    return (SHAMap)ret;
}

void
SHAMapFree(SHAMap m)
{
    SHAMapWrapper* w = (SHAMapWrapper*)m;
    delete w;
}

void
SHAMapAddStateItem(SHAMap m, char const* key, char const* value, unsigned valueSize)
{
    SHAMapWrapper* w = (SHAMapWrapper*)m;
    auto const k = xrpl::uint256::fromVoid(key);
    xrpl::Slice slice{value, valueSize};
    w->map.addItem(ripple::SHAMapNodeType::tnACCOUNT_STATE, ripple::make_shamapitem(k, slice));
}

void
SHAMapAddTxItem(
    SHAMap m,
    char const* tx,
    unsigned txSize,
    char const* metaData,
    unsigned metaDataSize
)
{
    SHAMapWrapper* w = (SHAMapWrapper*)m;
    xrpl::Slice slice1{tx, txSize};
    xrpl::Slice slice2{metaData, metaDataSize};
    // if the transaction (tx) type is not supported or corrupted, it will cause a crash
    xrpl::SerialIter sit(xrpl::Slice{tx, txSize});
    xrpl::STTx sttx{sit};
    xrpl::Serializer s(txSize + metaDataSize + 16);
    s.addVL(slice1);
    s.addVL(slice2);
    w->map.addItem(
        ripple::SHAMapNodeType::tnTRANSACTION_MD,
        ripple::make_shamapitem(sttx.getTransactionID(), s.slice())
    );
}

void
SHAMapUpdateStateItem(SHAMap m, char const* key, char const* value, unsigned valueSize)
{
    SHAMapWrapper* w = (SHAMapWrapper*)m;
    auto const k = xrpl::uint256::fromVoid(key);
    xrpl::Slice slice{value, valueSize};
    w->map.updateGiveItem(
        ripple::SHAMapNodeType::tnACCOUNT_STATE, ripple::make_shamapitem(k, slice)
    );
}

void
SHAMapDeleteKey(SHAMap m, char const* key)
{
    SHAMapWrapper* w = (SHAMapWrapper*)m;
    auto const k = xrpl::uint256::fromVoid(key);
    w->map.delItem(k);
}

void
SHAMapGetHash256(SHAMap m, char* hash)
{
    SHAMapWrapper* w = (SHAMapWrapper*)m;
    auto h = w->map.getHash().asUInt256();
    std::memcpy(hash, h.data(), xrpl::uint256::size());
}

void
SHAMapTest()
{
    ripple::SHAMap stateMap = ripple::SHAMap(ripple::SHAMapType::STATE);

    auto mm = "1B8590C01B0006EDFA9ED60296DD052DC5E90F99659B25014D08E1BC983515BC";
    xrpl::uint256 key = xrpl::uint256{mm};
    char const* bb = "";
    xrpl::Slice slice{bb, 0};
    stateMap.addItem(ripple::SHAMapNodeType::tnACCOUNT_STATE, ripple::make_shamapitem(key, slice));
    std::cout << stateMap.getHash().asUInt256() << std::endl;
}
